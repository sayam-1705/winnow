package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

func TestIsTerminalRejectsNonTerminals(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Error("/dev/null is a character device but not a terminal: prompting there would hang or auto-cancel")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if isTerminal(r) {
		t.Error("a pipe is not a terminal")
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("a regular file is not a terminal")
	}
}

func TestRealEngineIsWiredUp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := core.DefaultConfig()
	eng, err := realEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if eng.Env == nil || eng.Guard == nil || eng.Priv == nil || eng.Log == nil {
		t.Fatalf("engine is missing a part: %+v", eng)
	}
	if len(eng.Scanners) != 23 {
		t.Errorf("expected 23 scanners, got %d", len(eng.Scanners))
	}
	if eng.Env.Root != "/" {
		t.Errorf("the real engine must work on /, got %q", eng.Env.Root)
	}
}
