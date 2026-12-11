package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/gridctl/gridctl/pkg/runtime"
)

const (
	homebrewSymlink = "/opt/homebrew/bin/gridctl"
	caskroomBinary  = "/opt/homebrew/Caskroom/gridctl/1.0.0-rc.10/gridctl"
)

// stubSpecSeams replaces the runtime probe and symlink resolution. Tests
// that call it must not run in parallel.
func stubSpecSeams(t *testing.T, resolve func(string) (string, error)) {
	t.Helper()
	prevResolve, prevDetect := evalSymlinks, detectRuntime
	evalSymlinks = resolve
	detectRuntime = func(runtime.DetectOptions) (*runtime.RuntimeInfo, error) {
		return nil, errors.New("no runtime in tests")
	}
	t.Cleanup(func() {
		evalSymlinks = prevResolve
		detectRuntime = prevDetect
	})
}

func privacyNotes(notes []string) []string {
	var out []string
	for _, note := range notes {
		if strings.Contains(note, "privacy permissions") {
			out = append(out, note)
		}
	}
	return out
}

func privacyInput(platform Platform, local bool) BuildInput {
	return BuildInput{
		Platform:            platform,
		StackName:           "reminders",
		StackFile:           "/Users/u/stack.yaml",
		Home:                "/Users/u",
		Binary:              homebrewSymlink,
		Environ:             []string{"PATH=/usr/bin:/bin"},
		LocalProcessServers: local,
	}
}

func TestBuildSpec_PrivacyPermissionNote(t *testing.T) {
	resolved := func(string) (string, error) { return caskroomBinary, nil }
	failing := func(string) (string, error) { return "", errors.New("no such file") }
	cases := []struct {
		name     string
		platform Platform
		local    bool
		resolve  func(string) (string, error)
		wantPath string
	}{
		{name: "launchd resolved path", platform: PlatformLaunchd, local: true, resolve: resolved, wantPath: caskroomBinary},
		{name: "launchd resolution fails", platform: PlatformLaunchd, local: true, resolve: failing, wantPath: homebrewSymlink},
		{name: "launchd without local process", platform: PlatformLaunchd, local: false, resolve: resolved},
		{name: "systemd with local process", platform: PlatformSystemd, local: true, resolve: resolved},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubSpecSeams(t, tc.resolve)
			spec, notes, err := BuildSpec(t.Context(), privacyInput(tc.platform, tc.local))
			if err != nil {
				t.Fatalf("BuildSpec: %v", err)
			}
			if spec.Binary != homebrewSymlink {
				t.Fatalf("spec binary = %s, want %s", spec.Binary, homebrewSymlink)
			}
			got := privacyNotes(notes)
			if tc.wantPath == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected privacy note: %v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("privacy notes = %v, want exactly one", notes)
			}
			note := got[0]
			for _, want := range []string{"currently " + tc.wantPath, "upgraded", "macOS permission is lost after an upgrade"} {
				if !strings.Contains(note, want) {
					t.Errorf("note %q lacks %q", note, want)
				}
			}
		})
	}
}

func TestBuildSpec_PrivacyFlagLeavesUnitUnchanged(t *testing.T) {
	stubSpecSeams(t, func(string) (string, error) { return caskroomBinary, nil })
	for _, platform := range []Platform{PlatformLaunchd, PlatformSystemd} {
		t.Run(string(platform), func(t *testing.T) {
			with, _, err := BuildSpec(t.Context(), privacyInput(platform, true))
			if err != nil {
				t.Fatal(err)
			}
			without, _, err := BuildSpec(t.Context(), privacyInput(platform, false))
			if err != nil {
				t.Fatal(err)
			}
			withText, err := Render(with)
			if err != nil {
				t.Fatal(err)
			}
			withoutText, err := Render(without)
			if err != nil {
				t.Fatal(err)
			}
			if withText != withoutText {
				t.Fatalf("flag changed the unit\n--- with ---\n%s\n--- without ---\n%s", withText, withoutText)
			}
			if strings.Contains(withText, caskroomBinary) {
				t.Fatalf("unit names the resolved binary:\n%s", withText)
			}
		})
	}
}
