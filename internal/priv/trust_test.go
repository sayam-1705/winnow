package priv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

func TestTrustedBinaryRefusesWritableAndForeignFiles(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "winnow")
	if err := os.WriteFile(f, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// group/world writable file: never trusted, whoever owns it
	if err := os.Chmod(f, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := TrustedBinary(f); err == nil {
		t.Error("a world-writable binary must not be trusted")
	}
	if err := os.Chmod(f, 0o755); err != nil {
		t.Fatal(err)
	}
	// a world-writable folder above it: never trusted
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := TrustedBinary(f); err == nil {
		t.Error("a binary in a world-writable folder must not be trusted")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// owned by root and tight: trusted; owned by anyone else: refused
	err := TrustedBinary(f)
	if os.Geteuid() == 0 {
		if err != nil {
			t.Errorf("a root-owned binary in root-owned folders should be trusted: %v", err)
		}
	} else if err == nil {
		t.Error("a binary owned by an unprivileged user must not be trusted")
	}
	if err := TrustedBinary(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing file is not trusted")
	}
}

func TestTrustedBinaryFollowsSymlinks(t *testing.T) {
	// a root-owned link to a user-writable target must be judged by the target
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	if err := os.WriteFile(target, []byte("x"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o777); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := TrustedBinary(link); err == nil {
		t.Error("the target's permissions decide, not the link's")
	}
}

func TestClientRefusesPkexecForUntrustedBinary(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W -f=${db:Status-Abbrev} oldpkg", "rc ")
	dir := t.TempDir()
	self := filepath.Join(dir, "winnow")
	if err := os.WriteFile(self, []byte("x"), 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(self, 0o777)
	called := false
	c := &Client{V: v, Self: self, IsRoot: func() bool { return false }, // Trusted left nil: the real check
		Exec: func(context.Context, string, ...string) error { called = true; return nil }}
	err := c.Do(context.Background(), core.OpDpkgPurgeRC, []string{"oldpkg"})
	if err == nil || !strings.Contains(err.Error(), "root-owned") {
		t.Errorf("err = %v", err)
	}
	if called {
		t.Fatal("pkexec must never be started for an untrusted binary")
	}
}

func TestResolveToolUsesFixedDirectoriesOnly(t *testing.T) {
	dir := t.TempDir()
	evil := filepath.Join(dir, "apt-get")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if p, err := resolveToolIn([]string{"/nonexistent-dir"}, "apt-get"); err == nil {
		t.Errorf("resolved %s outside the fixed directories", p)
	}
	for _, bad := range []string{"", "../bin/sh", "/bin/sh", "a/b", evil} {
		if _, err := resolveTool(bad); err == nil {
			t.Errorf("%q must be refused: tools are named, not pathed", bad)
		}
	}
	if p, err := resolveToolIn([]string{dir}, "apt-get"); err != nil || p != evil {
		t.Errorf("resolve in a given dir = %q, %v", p, err)
	}
	if p, err := resolveTool("sh"); err != nil || !strings.HasPrefix(p, "/bin/") && !strings.HasPrefix(p, "/usr/bin/") {
		t.Errorf("sh resolved to %q, %v", p, err)
	}
}

func TestCleanEnvInheritsNothing(t *testing.T) {
	t.Setenv("LD_PRELOAD", "/tmp/evil.so")
	t.Setenv("PATH", "/tmp/evil")
	t.Setenv("HTTP_PROXY", "http://evil")
	env := cleanEnv([]string{"DEBIAN_FRONTEND=noninteractive"})
	joined := strings.Join(env, "\n")
	for _, bad := range []string{"LD_PRELOAD", "evil", "HTTP_PROXY"} {
		if strings.Contains(joined, bad) {
			t.Errorf("clean environment leaked %s: %v", bad, env)
		}
	}
	for _, want := range []string{"PATH=" + safePath, "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive"} {
		if !strings.Contains(joined, want) {
			t.Errorf("clean environment is missing %s: %v", want, env)
		}
	}
}

func stubTool(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := safeDirs
	safeDirs = []string{dir}
	t.Cleanup(func() { safeDirs = old })
}

func TestExecuteExplainsALockedPackageManager(t *testing.T) {
	v, _ := newValidator(t)
	stubTool(t, "apt-get", `echo "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 1234 (unattended-upgr)"; exit 100`)
	err := v.Execute(context.Background(), &Plan{Argv: []string{"apt-get", "-y", "autoremove"}})
	if err == nil || !strings.Contains(err.Error(), "another package manager is running") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Errorf("err = %v", err)
	}
	stubTool(t, "apt-get", `echo "E: dpkg was interrupted, you must manually run 'dpkg --configure -a'"; exit 100`)
	err = v.Execute(context.Background(), &Plan{Argv: []string{"apt-get", "-y", "autoremove"}})
	if err == nil || !strings.Contains(err.Error(), "dpkg --configure -a") {
		t.Errorf("err = %v", err)
	}
	// other failures keep their raw output so nothing is hidden
	stubTool(t, "apt-get", `echo "E: Unable to locate package nothere"; exit 100`)
	err = v.Execute(context.Background(), &Plan{Argv: []string{"apt-get", "-y", "remove", "nothere"}})
	if err == nil || !strings.Contains(err.Error(), "Unable to locate package nothere") {
		t.Errorf("err = %v", err)
	}
}

func TestExecuteRunsWithACleanEnvironment(t *testing.T) {
	v, _ := newValidator(t)
	out := filepath.Join(t.TempDir(), "env.txt")
	stubTool(t, "apt-get", `env > "`+out+`"`)
	t.Setenv("LD_PRELOAD", "/tmp/evil.so")
	t.Setenv("SECRET_TOKEN", "hunter2")
	if err := v.Execute(context.Background(), &Plan{Argv: []string{"apt-get", "clean"}, Env: []string{"DEBIAN_FRONTEND=noninteractive"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, bad := range []string{"LD_PRELOAD", "SECRET_TOKEN", "evil"} {
		if strings.Contains(got, bad) {
			t.Errorf("the helper's environment leaked %s:\n%s", bad, got)
		}
	}
	if !strings.Contains(got, "DEBIAN_FRONTEND=noninteractive") || !strings.Contains(got, "PATH="+safePath) {
		t.Errorf("expected fixed PATH and plan env:\n%s", got)
	}
}
