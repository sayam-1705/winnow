package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/scanners"
)

func TestCompletionScriptsMentionEveryCommandAndScanner(t *testing.T) {
	cmds := []string{"scan", "clean", "explain", "packages", "apps", "ignore", "config", "list", "log", "gui", "completion", "version"}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		h := newHarness(t, false, "")
		if code := h.run("completion", shell); code != ExitOK {
			t.Fatalf("%s = %d %s", shell, code, h.err.String())
		}
		out := h.out.String()
		for _, c := range cmds {
			if !strings.Contains(out, c) {
				t.Errorf("%s completion lacks command %q", shell, c)
			}
		}
		for _, sc := range scanners.All() {
			if !strings.Contains(out, sc.Info().ID) {
				t.Errorf("%s completion lacks scanner %q", shell, sc.Info().ID)
			}
		}
	}
}

func TestCompletionUsage(t *testing.T) {
	h := newHarness(t, false, "")
	if h.run("completion") != ExitUsage || h.run("completion", "powershell") != ExitUsage {
		t.Error("missing or unknown shell must be a usage error")
	}
	if !strings.Contains(h.err.String(), "powershell") {
		t.Errorf("error should name the bad shell: %s", h.err.String())
	}
}

func TestBashCompletionIsValidSyntax(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	h := newHarness(t, false, "")
	h.run("completion", "bash")
	f := t.TempDir() + "/c.bash"
	os.WriteFile(f, h.out.Bytes(), 0o644)
	if out, err := exec.Command(bash, "-n", f).CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v\n%s", err, out)
	}
}
