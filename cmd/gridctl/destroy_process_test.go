//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gridctl/gridctl/pkg/state"
)

// TestRunDestroy_RealDaemonKeepsState starts a real gateway and checks that
// a keep-path destroy rewrites the state file after the daemon's own
// shutdown delete. The child binary is built without -race; the defect is
// an ordering bug between processes.
func TestRunDestroy_RealDaemonKeepsState(t *testing.T) {
	bin := buildCallBinary(t)

	t.Run("detached", func(t *testing.T) {
		d := startDestroyTestDaemon(t, bin, false)
		fake := swapDestroyKeepRuntime(t)
		stubDestroySupervisedStop(t, supervisedStop{})

		stdout, err := runDestroyCaptured(t, d.name)
		assertKeptDestroyState(t, d, stdout, err, false)

		assertExplicitRuntimeRemovesKept(t, fake, d.name, stdout)
	})

	t.Run("foreground", func(t *testing.T) {
		d := startDestroyTestDaemon(t, bin, true)
		fake := swapDestroyKeepRuntime(t)
		stubDestroySupervisedStop(t, supervisedStop{})

		stdout, err := runDestroyCaptured(t, d.name)
		assertKeptDestroyState(t, d, stdout, err, false)

		assertExplicitRuntimeRemovesKept(t, fake, d.name, stdout)
	})

	t.Run("supervised", func(t *testing.T) {
		d := startDestroyTestDaemon(t, bin, true)
		fake := swapDestroyKeepRuntime(t)
		origKill := killDaemonForDestroy
		killDaemonForDestroy = func(*state.DaemonState) error {
			t.Error("killDaemonForDestroy called for a supervised gateway")
			return nil
		}
		t.Cleanup(func() { killDaemonForDestroy = origKill })
		origStop := stopSupervisedService
		t.Cleanup(func() { stopSupervisedService = origStop })
		stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
			proc, findErr := os.FindProcess(d.pid)
			if findErr != nil {
				t.Errorf("find daemon: %v", findErr)
			} else if err := proc.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Errorf("signal daemon %d: %v", d.pid, err)
			}
			// Reap our child so a zombie does not still answer signal 0.
			deadline := time.Now().Add(10 * time.Second)
			for state.VerifyPID(d.pid) && time.Now().Before(deadline) {
				if d.exitErr != nil {
					select {
					case <-d.exitErr:
					default:
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			if state.VerifyPID(d.pid) {
				t.Errorf("supervised daemon %d did not exit", d.pid)
			}
			return supervisedStop{
				present:     true,
				kind:        "systemd unit",
				path:        filepath.Join(d.home, "gridctl.service"),
				ownedPID:    d.pid,
				stoppedUnit: true,
			}, nil
		}

		stdout, err := runDestroyCaptured(t, d.name)
		assertKeptDestroyState(t, d, stdout, err, true)

		assertExplicitRuntimeRemovesKept(t, fake, d.name, stdout)
	})

	t.Run("explicit runtime", func(t *testing.T) {
		d := startDestroyTestDaemon(t, bin, false)
		swapDestroyKeepRuntime(t)
		stubDestroySupervisedStop(t, supervisedStop{})
		runtimeFlag = "podman"

		stdout, err := runDestroyCaptured(t, d.name)
		if err != nil {
			t.Fatalf("runDestroy err = %v, want nil\n%s", err, stdout)
		}
		if _, loadErr := state.Load(d.name); loadErr == nil {
			t.Fatal("explicit runtime left the state file")
		}
		if strings.Contains(stdout, "the state file was kept") {
			t.Fatalf("explicit runtime claimed the state file was kept:\n%s", stdout)
		}
	})
}

type destroyTestDaemon struct {
	name      string
	home      string
	stackPath string
	port      int
	pid       int
	cmd       *exec.Cmd
	exited    <-chan struct{}
	exitErr   <-chan error
}

func startDestroyTestDaemon(t *testing.T, bin string, foreground bool) *destroyTestDaemon {
	t.Helper()
	home := t.TempDir()
	t.Setenv(state.HomeEnv, home)
	t.Setenv("HOME", home)
	t.Setenv("GRIDCTL_RUNTIME", "")
	origFlag := runtimeFlag
	runtimeFlag = ""
	t.Cleanup(func() { runtimeFlag = origFlag })

	name := "keep" + strings.ReplaceAll(strings.ToLower(t.Name()), "/", "")
	stackPath := filepath.Join(home, "stack.yaml")
	if err := os.WriteFile(stackPath, []byte("version: \"1\"\nname: "+name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	port := closedPort(t)
	args := []string{"apply", stackPath, "--port", strconv.Itoa(port), "--quiet"}
	if foreground {
		args = []string{"apply", stackPath, "-f", "--port", strconv.Itoa(port), "--quiet"}
	}

	cmd := exec.Command(bin, args...)
	cmd.Dir = home
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GRIDCTL_HOME=" + home,
		"NO_COLOR=1",
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output

	d := &destroyTestDaemon{name: name, home: home, stackPath: stackPath, port: port, cmd: cmd}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("apply output:\n%s", output.String())
			if logData, err := os.ReadFile(filepath.Join(home, ".gridctl", "logs", name+".log")); err == nil {
				t.Logf("daemon log:\n%s", logData)
			}
		}
		if d.pid > 0 && state.VerifyPID(d.pid) {
			if proc, err := os.FindProcess(d.pid); err == nil {
				_ = proc.Kill()
			}
		}
	})

	if foreground {
		if err := cmd.Start(); err != nil {
			t.Fatalf("start foreground apply: %v", err)
		}
		exited := make(chan struct{})
		exitErr := make(chan error, 1)
		d.exited = exited
		d.exitErr = exitErr
		go func() {
			err := cmd.Wait()
			exitErr <- err
			close(exited)
		}()
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
			}
		})
		d.pid = waitDestroyDaemon(t, name, 45*time.Second, exited, &output)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd = exec.CommandContext(ctx, bin, args...)
		cmd.Dir = home
		cmd.Env = d.cmd.Env
		out, err := cmd.CombinedOutput()
		output.Write(out)
		if err != nil {
			t.Fatalf("apply: %v\n%s", err, output.String())
		}
		d.pid = waitDestroyDaemon(t, name, 10*time.Second, nil, &output)
	}

	body := "version: \"1\"\nname: " + name + "\nmcp-servers:\n  - name: box\n    image: alpine:3\n    port: 3000\n"
	if err := os.WriteFile(stackPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func waitDestroyDaemon(t *testing.T, name string, timeout time.Duration, exited <-chan struct{}, output *bytes.Buffer) int {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if exited != nil {
			select {
			case <-exited:
				t.Fatalf("daemon exited before state was running\n%s", output.String())
			default:
			}
		}
		st, err := state.Load(name)
		if err == nil && st != nil && state.IsRunning(st) {
			return st.PID
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("daemon %s did not become ready: %v\n%s", name, last, output.String())
	return 0
}

func swapDestroyKeepRuntime(t *testing.T) *destroyFakeRuntime {
	t.Helper()
	fake := &destroyFakeRuntime{}
	swapDestroyRuntime(t, fake)
	return fake
}

func stubDestroySupervisedStop(t *testing.T, stop supervisedStop) {
	t.Helper()
	orig := stopSupervisedService
	stopSupervisedService = func(context.Context, string) (supervisedStop, error) {
		return stop, nil
	}
	t.Cleanup(func() { stopSupervisedService = orig })
}

func runDestroyCaptured(t *testing.T, name string) (string, error) {
	t.Helper()
	var runErr error
	stdout, stderr := captureStdStreams(t, func() {
		runErr = runDestroy(name)
	})
	return stdout + stderr, runErr
}

func assertKeptDestroyState(t *testing.T, d *destroyTestDaemon, stdout string, err error, wantUnit bool) {
	t.Helper()
	if err != nil {
		t.Fatalf("runDestroy err = %v, want nil\n%s", err, stdout)
	}
	st, loadErr := state.Load(d.name)
	if loadErr != nil {
		t.Fatalf("state file was removed or unreadable: %v\n%s", loadErr, stdout)
	}
	if st.PID != 0 {
		t.Fatalf("PID = %d, want 0", st.PID)
	}
	if st.StackFile != d.stackPath {
		t.Fatalf("StackFile = %q, want %q", st.StackFile, d.stackPath)
	}
	if st.Port != d.port {
		t.Fatalf("Port = %d, want %d", st.Port, d.port)
	}
	if state.VerifyPID(d.pid) {
		t.Fatalf("daemon pid %d still running", d.pid)
	}
	for _, want := range []string{
		"the state file was kept",
		"gridctl --runtime <docker|podman> destroy " + d.stackPath,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output missing %q\nstdout=%s", want, stdout)
		}
	}
	unit := "gridctl service uninstall " + d.name
	if wantUnit {
		if !strings.Contains(stdout, unit) || !strings.Contains(stdout, "also clears the kept state file") {
			t.Errorf("output missing unit sentence %q\nstdout=%s", unit, stdout)
		}
	} else if strings.Contains(stdout, "service uninstall") {
		t.Errorf("output contains the unit sentence\nstdout=%s", stdout)
	}
}

func assertExplicitRuntimeRemovesKept(t *testing.T, fake *destroyFakeRuntime, name, prior string) {
	t.Helper()
	if strings.Contains(prior, "not found") {
		t.Fatalf("keep-path output contained %q:\n%s", "not found", prior)
	}
	before := fake.downs
	runtimeFlag = "podman"
	stdout, err := runDestroyCaptured(t, name)
	if err != nil {
		t.Fatalf("explicit rerun err = %v, want nil\n%s", err, stdout)
	}
	if strings.Contains(stdout, "not found") {
		t.Fatalf("explicit rerun reported not found:\n%s", stdout)
	}
	if _, loadErr := state.Load(name); loadErr == nil {
		t.Fatal("explicit rerun left the state file")
	}
	if fake.downs-before != 2 {
		t.Fatalf("downs delta = %d, want 2", fake.downs-before)
	}
}
