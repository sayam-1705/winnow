package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

func writeConfig(t *testing.T, h *harness, text string) {
	t.Helper()
	p := core.ConfigPath(h.env.Home)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

var idRe = regexp.MustCompile(`\b[a-z][a-z0-9-]*:[0-9a-f]{10}\b`)

func TestIgnoreHidesAndRestoresAnItem(t *testing.T) {
	h := newHarness(t, false, "")
	h.seedTmp(t, "keep-this.tar", 4096, 30)
	h.seedTmp(t, "drop-this.tar", 4096, 30)
	h.run("scan", "--only", "temp")
	var id string
	for _, line := range strings.Split(h.out.String(), "\n") {
		if strings.Contains(line, "keep-this.tar") {
			id = idRe.FindString(line)
		}
	}
	if id == "" {
		t.Fatalf("no id in scan output:\n%s", h.out.String())
	}
	if code := h.run("ignore", id); code != ExitOK || !strings.Contains(h.out.String(), "Hidden: "+id) {
		t.Fatalf("ignore = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	h.run("scan", "--only", "temp")
	out := h.out.String()
	if strings.Contains(out, "keep-this.tar") || !strings.Contains(out, "drop-this.tar") {
		t.Errorf("ignored item must disappear, others stay:\n%s", out)
	}
	if !strings.Contains(out, "1 items are hidden by your ignore list") {
		t.Errorf("scan must say something is hidden:\n%s", out)
	}
	// a cleanup must never touch the hidden item
	if code := h.run("clean", "--only", "temp", "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if !exists(filepath.Join(h.env.Root, "tmp", "keep-this.tar")) || exists(filepath.Join(h.env.Root, "tmp", "drop-this.tar")) {
		t.Error("clean must skip the ignored file and remove the other")
	}
	if code := h.run("ignore", "--list"); code != ExitOK || !strings.Contains(h.out.String(), id) {
		t.Errorf("--list:\n%s", h.out.String())
	}
	if code := h.run("ignore", "--remove", id); code != ExitOK {
		t.Fatal(h.err.String())
	}
	h.run("scan", "--only", "temp")
	if !strings.Contains(h.out.String(), "keep-this.tar") {
		t.Errorf("item should be back:\n%s", h.out.String())
	}
	if code := h.run("ignore", "--remove", id); code == ExitOK {
		t.Error("removing an id that is not listed should fail")
	}
}

func TestIgnoreInputValidation(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run("ignore"); code != ExitUsage {
		t.Errorf("no args = %d", code)
	}
	if code := h.run("ignore", "../etc"); code != ExitUsage {
		t.Errorf("bad id = %d", code)
	}
	if code := h.run("ignore", "temp:0123456789"); code != ExitFailure || !strings.Contains(h.err.String(), "not found") {
		t.Errorf("unknown id = %d\n%s", code, h.err.String())
	}
	if code := h.run("ignore", "--list"); code != ExitOK || !strings.Contains(h.out.String(), "No items are hidden") {
		t.Errorf("empty list:\n%s", h.out.String())
	}
}

func TestConfigInitAndShow(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run("config"); code != ExitOK || !strings.Contains(h.out.String(), "not created yet") {
		t.Fatalf("config = %d\n%s", code, h.out.String())
	}
	if code := h.run("config", "--init"); code != ExitOK {
		t.Fatal(h.err.String())
	}
	if _, err := os.Stat(core.ConfigPath(h.env.Home)); err != nil {
		t.Fatal("config file not created")
	}
	writeConfig(t, h, "max_items = 7\n")
	h.run("config", "--init")
	if !strings.Contains(h.out.String(), "already exists") {
		t.Errorf("init must never overwrite:\n%s", h.out.String())
	}
	if b, _ := os.ReadFile(core.ConfigPath(h.env.Home)); string(b) != "max_items = 7\n" {
		t.Error("existing file was overwritten")
	}
	h.run("config")
	if out := h.out.String(); !strings.Contains(out, "in use") || !strings.Contains(out, "max_items        = 7") {
		t.Errorf("config show:\n%s", out)
	}
}

func TestConfigFileSetsDefaultsAndFlagsOverride(t *testing.T) {
	h := newHarness(t, false, "")
	writeConfig(t, h, "tmp_age = \"90d\"\n")
	h.seedTmp(t, "a.tar", 4096, 30)
	h.run("scan", "--only", "temp")
	if strings.Contains(h.out.String(), "a.tar") {
		t.Errorf("tmp_age=90d from the file should hide a 30 day old file:\n%s", h.out.String())
	}
	h.run("scan", "--only", "temp", "--tmp-age", "7d")
	if !strings.Contains(h.out.String(), "a.tar") {
		t.Errorf("the flag must override the file:\n%s", h.out.String())
	}
}

func TestConfigMaxRiskDefault(t *testing.T) {
	h := newHarness(t, false, "")
	writeConfig(t, h, "max_risk = \"high\"\n")
	h.seedTmp(t, "a.tar", 4096, 30)
	if code := h.run("clean", "--only", "temp", "--dry-run"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if code := h.run("clean", "--only", "temp", "--dry-run", "--max-risk", "nonsense"); code != ExitUsage {
		t.Errorf("flag validation still applies: %d", code)
	}
}

func TestBrokenConfigStopsWithLineNumber(t *testing.T) {
	h := newHarness(t, false, "")
	writeConfig(t, h, "max_items = 5\ntypo_setting = 1\n")
	for _, args := range [][]string{{"scan"}, {"clean", "--dry-run"}} {
		if code := h.run(args...); code != ExitUsage {
			t.Errorf("%v = %d", args, code)
		}
		if e := h.err.String(); !strings.Contains(e, "line 2") || !strings.Contains(e, "typo_setting") {
			t.Errorf("%v error:\n%s", args, e)
		}
	}
	if code := h.run("config"); code != ExitUsage {
		t.Errorf("config on a broken file = %d", code)
	}
	if code := h.run("list"); code != ExitOK {
		t.Errorf("'list' must still work: %d", code)
	}
}
