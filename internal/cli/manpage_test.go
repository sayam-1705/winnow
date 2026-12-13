package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestManPageCoversEveryCommandAndFlag(t *testing.T) {
	b, err := os.ReadFile("../../packaging/winnow.1")
	if err != nil {
		t.Fatal(err)
	}
	page := strings.ReplaceAll(string(b), `\-`, "-")
	for _, c := range []string{"scan", "clean", "explain", "packages", "apps", "ignore", "config", "list", "log", "gui", "completion", "version"} {
		if !strings.Contains(page, ".B "+c) {
			t.Errorf("man page does not document %q", c)
		}
	}
	for _, f := range []string{"--only", "--deep", "--root", "--exclude", "--tmp-age", "--large-size", "--large-age", "--dup-min-size", "--node-modules-age", "--journal-keep", "--max-risk", "--select", "--all-in", "--dry-run", "--yes", "--permanent", "--reinstall", "--init", "--list", "--remove", "--filter"} {
		if !strings.Contains(page, f) {
			t.Errorf("man page does not mention %q", f)
		}
	}
	for _, p := range []string{"config.toml", "ignore", "actions.jsonl"} {
		if !strings.Contains(page, p) {
			t.Errorf("man page does not mention the file %q", p)
		}
	}
	if man, err := exec.LookPath("man"); err == nil {
		cmd := exec.Command(man, "-l", "--warnings=all", "../../packaging/winnow.1")
		if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "warning") {
			t.Logf("man reported: %v\n%s", err, out)
		}
	}
}
