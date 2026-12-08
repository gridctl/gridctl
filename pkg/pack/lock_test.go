package pack

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestStackSpec_ScalarRoundTrip(t *testing.T) {
	for _, raw := range []string{
		"apiVersion: gridctl.dev/v1\nkind: Pack\nname: neteng\nstack: stack.yaml\n",
		"apiVersion: gridctl.dev/v1\nkind: Pack\nname: neteng\nstack:\n  file: stack.yaml\n",
	} {
		m, err := Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if m.Stack.File != "stack.yaml" || m.Stack.Extends != "" {
			t.Fatalf("stack = %+v", m.Stack)
		}
		out, err := yaml.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), "stack: stack.yaml\n") {
			t.Fatalf("yaml =\n%s", out)
		}
		if strings.Contains(string(out), "file:") {
			t.Fatalf("stack emitted a mapping:\n%s", out)
		}
		js, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(js), `"stack":"stack.yaml"`) {
			t.Fatalf("json = %s", js)
		}
	}
}

func TestStackSpec_ExtendsRefused(t *testing.T) {
	cases := map[string]string{
		"file and extends": "apiVersion: gridctl.dev/v1\nkind: Pack\nname: netops\nstack:\n  file: servers.yaml\n  extends: infra\n",
		"extends only":     "apiVersion: gridctl.dev/v1\nkind: Pack\nname: netops\nstack:\n  extends: infra\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(raw))
			assertBoostersRemoved(t, err)
		})
	}
	t.Run("json extends only", func(t *testing.T) {
		var m Manifest
		if err := json.Unmarshal([]byte(`{"apiVersion":"gridctl.dev/v1","kind":"Pack","name":"netops","stack":{"extends":"infra"}}`), &m); err != nil {
			t.Fatal(err)
		}
		assertBoostersRemoved(t, m.Validate())
	})
}

func assertBoostersRemoved(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrBoostersRemoved) {
		t.Fatalf("err = %v, want ErrBoostersRemoved", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "pack boosters were removed in v1.0.0-rc.11") || !strings.Contains(msg, "stack file") {
		t.Fatalf("message = %q", msg)
	}
	if strings.Contains(msg, "unknown stack field") {
		t.Fatalf("message = %q", msg)
	}
}

func TestStackSpec_Rejects(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"empty mapping", "apiVersion: gridctl.dev/v1\nkind: Pack\nname: netops\nstack: {}\n", "stack mapping requires file"},
		{"unknown key", "apiVersion: gridctl.dev/v1\nkind: Pack\nname: netops\nstack:\n  file: servers.yaml\n  gateway: true\n", "unknown stack field \"gateway\""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	t.Run("json empty mapping", func(t *testing.T) {
		var m Manifest
		err := json.Unmarshal([]byte(`{"apiVersion":"gridctl.dev/v1","kind":"Pack","name":"netops","stack":{}}`), &m)
		if err == nil || !strings.Contains(err.Error(), "stack mapping requires file") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestParseLockFile_IgnoresExtendsMap(t *testing.T) {
	raw := "version: 1\npack: netops\nmanifestDigest: sha256:ab\nextends:\n  infra:\n    repo: https://token@example.com/infra.git\n    commit: abc\n"
	got, err := ParseLockFile([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Pack != "netops" {
		t.Fatalf("lock = %+v", got)
	}
}

func TestParseLockFile_NewerVersion(t *testing.T) {
	_, err := ParseLockFile([]byte("version: 2\npack: demo\nmanifestDigest: sha256:ab\n"))
	if err == nil || !errors.Is(err, ErrNewerPackLockVersion) {
		t.Fatal(err)
	}
	want := "pack lock was written by a newer gridctl version (gridctl-pack.lock.yaml is version 2, this gridctl supports 1; upgrade gridctl)"
	if err.Error() != want {
		t.Fatalf("message = %q", err.Error())
	}
}

func TestParseLockFile_Rejects(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"missing version", "pack: demo\n", "positive integer"},
		{"zero version", "version: 0\npack: demo\n", "positive integer"},
		{"userinfo", "version: 1\npack: demo\nmanifestDigest: sha256:ab\nsources:\n  netops:\n    repo: https://token@gitlab.example.com/netops.git\n    commit: 0123456789abcdef0123456789abcdef01234567\n", "userinfo"},
		{"ssh password", "version: 1\npack: demo\nmanifestDigest: sha256:ab\nsources:\n  netops:\n    repo: ssh://git:secret@gitlab.example.com/netops.git\n    commit: 0123456789abcdef0123456789abcdef01234567\n", "userinfo"},
		{"short commit", "version: 1\npack: demo\nmanifestDigest: sha256:ab\nsources:\n  netops:\n    repo: https://gitlab.example.com/netops.git\n    commit: abcdef\n", "40-character"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseLockFile([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLockFile_SSHUsernameRoundTrip(t *testing.T) {
	const repo = "ssh://git@gitlab.example.com/network/netops.git"
	raw := "version: 1\npack: demo\nmanifestDigest: sha256:ab\nsources:\n  netops:\n    repo: " + repo + "\n    commit: 0123456789abcdef0123456789abcdef01234567\n"
	got, err := ParseLockFile([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Sources["netops"].Repo != repo {
		t.Fatalf("repo = %s", got.Sources["netops"].Repo)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, LockFileName)
	if err := WriteLockFile(path, got); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseLockFile(written)
	if err != nil {
		t.Fatal(err)
	}
	if again.Sources["netops"].Repo != repo {
		t.Fatalf("written repo = %s", again.Sources["netops"].Repo)
	}
}

func TestWriteLockFile_SortedAndAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LockFileName)
	lf := &LockFile{
		Version:        1,
		Pack:           "demo",
		ManifestDigest: "sha256:abc",
		Sources: map[string]LockedSource{
			"zeta":  {Repo: "https://example.com/zeta.git", Commit: "0123456789abcdef0123456789abcdef01234567"},
			"alpha": {Repo: "https://example.com/alpha.git", Ref: "main", Commit: "abcdef0123456789abcdef0123456789abcdef01"},
		},
	}
	if err := WriteLockFile(path, lf); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasSuffix(text, "\n") {
		t.Fatal("missing trailing newline")
	}
	if strings.Index(text, "alpha:") > strings.Index(text, "zeta:") {
		t.Fatalf("keys not sorted:\n%s", text)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	got, err := ParseLockFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sources["alpha"].Ref != "main" || got.Pack != "demo" {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestManifestDigest_IgnoresAuthAndComments(t *testing.T) {
	base := `apiVersion: gridctl.dev/v1
kind: Pack
name: demo
# a comment that must not stale the lock
description: changed freely
sources:
  netops:
    repo: https://gitlab.example.com/netops.git
    ref: v2.3.0
    auth:
      method: token
      credential_ref: ${var:GIT_TOKEN}
stack:
  file: servers.yaml
`
	otherAuth := strings.Replace(base, "GIT_TOKEN", "OTHER", 1)
	noComment := strings.Replace(base, "# a comment that must not stale the lock\n", "", 1)
	a, err := Parse([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse([]byte(otherAuth))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte(noComment))
	if err != nil {
		t.Fatal(err)
	}
	if ManifestDigest(a) != ManifestDigest(b) || ManifestDigest(a) != ManifestDigest(c) {
		t.Fatalf("digest changed: %s %s %s", ManifestDigest(a), ManifestDigest(b), ManifestDigest(c))
	}
	if !strings.HasPrefix(ManifestDigest(a), "sha256:") {
		t.Fatalf("digest = %s", ManifestDigest(a))
	}
}

func TestManifestDigest_Pinned(t *testing.T) {
	empty := &Manifest{APIVersion: APIVersion, Kind: Kind, Name: "demo"}
	if got, want := ManifestDigest(empty), "sha256:82722638ece5b88ac62c3c6a1f365bf4b84615dcf88a0cf362993354ae002349"; got != want {
		t.Fatalf("no-source digest = %s, want %s", got, want)
	}
	one := &Manifest{APIVersion: APIVersion, Kind: Kind, Name: "demo", Sources: map[string]Source{
		"shared": {Repo: "https://example.com/shared.git", Ref: "v1", Path: "skills"},
	}}
	if got, want := ManifestDigest(one), "sha256:79cf6b522df6f40ae450b7df282da4da1a76b5b163e66cf776a4d4ef656543fe"; got != want {
		t.Fatalf("one-source digest = %s, want %s", got, want)
	}
}
