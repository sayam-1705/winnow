// Package testutil provides fakes for testing scanners and the engine
// without touching a real system.
package testutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
)

// FakeRunner returns canned output for exact command lines.
type FakeRunner struct {
	mu        sync.Mutex
	responses map[string]response
	Calls     []string
}

type response struct {
	out string
	err error
}

// NewFakeRunner returns an empty FakeRunner.
func NewFakeRunner() *FakeRunner { return &FakeRunner{responses: map[string]response{}} }

// On registers stdout for a full command line such as "snap list --all".
func (f *FakeRunner) On(cmdline, out string) *FakeRunner {
	f.responses[cmdline] = response{out: out}
	return f
}

// OnErr registers an error result for a command line.
func (f *FakeRunner) OnErr(cmdline string, err error) *FakeRunner {
	f.responses[cmdline] = response{err: err}
	return f
}

// OnBoth registers output and an error together, like a command that prints
// useful output and then exits non-zero (npm ls does this).
func (f *FakeRunner) OnBoth(cmdline, out string, err error) *FakeRunner {
	f.responses[cmdline] = response{out: out, err: err}
	return f
}

// Run implements core.Runner.
func (f *FakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	f.mu.Lock()
	f.Calls = append(f.Calls, key)
	r, ok := f.responses[key]
	f.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("fake runner: unexpected command %q", key)
	}
	return []byte(r.out), r.err
}

// Has reports true when any registered command starts with name.
func (f *FakeRunner) Has(name string) bool {
	for k := range f.responses {
		if k == name || strings.HasPrefix(k, name+" ") {
			return true
		}
	}
	return false
}

// FixedNow is the clock used by NewEnv.
var FixedNow = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// NewEnv returns an Env rooted in a fresh temporary directory with a home
// folder at <root>/home/tester and a FakeRunner.
func NewEnv(t testing.TB) (*core.Env, *FakeRunner) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home", "tester")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	fr := NewFakeRunner()
	return &core.Env{
		Root:   root,
		Home:   home,
		UID:    os.Geteuid(),
		Kernel: "6.8.0-45-generic",
		Now:    func() time.Time { return FixedNow },
		Run:    fr,
		Cfg:    core.DefaultConfig(),
	}, fr
}

// WriteFile creates path (and parents) holding size bytes with the given
// modification time.
func WriteFile(t testing.TB, path string, size int, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// WriteContent creates path with specific content and mtime.
func WriteContent(t testing.TB, path string, content []byte, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// Mkdir creates a directory and sets its mtime.
func Mkdir(t testing.TB, path string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// DaysAgo returns FixedNow minus n days.
func DaysAgo(n int) time.Time { return FixedNow.Add(-time.Duration(n) * 24 * time.Hour) }
