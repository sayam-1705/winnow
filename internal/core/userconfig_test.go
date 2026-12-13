package core_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
)

func loadCfg(t *testing.T, text string) (core.Config, core.FileSettings, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := core.DefaultConfig()
	st, err := core.LoadFileSettings(p, &cfg)
	return cfg, st, err
}

func TestConfigMissingFileIsFine(t *testing.T) {
	cfg := core.DefaultConfig()
	want := cfg
	st, err := core.LoadFileSettings(filepath.Join(t.TempDir(), "nope"), &cfg)
	if err != nil || st.MaxRisk != "" || cfg.MaxItems != want.MaxItems {
		t.Fatalf("missing file: %v %+v", err, st)
	}
}

func TestConfigEveryKey(t *testing.T) {
	cfg, st, err := loadCfg(t, `# comment
max_risk = "medium"   # trailing comment
tmp_age = "3d"
large_size = "1G"
large_age = "30d"
dup_min_size = "2M"
node_modules_age = "12w"
journal_keep = "500M"
max_items = 25
roots = ["~/Projects", "/srv/data"]
exclude = ["~/Projects/keep # forever"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if st.MaxRisk != "medium" || st.JournalKeep != "500M" {
		t.Errorf("settings %+v", st)
	}
	if cfg.TmpAge != 3*24*time.Hour || cfg.LargeAge != 30*24*time.Hour || cfg.NodeModulesAge != 12*7*24*time.Hour {
		t.Errorf("durations %+v", cfg)
	}
	if cfg.LargeSize != 1<<30 || cfg.DupMinSize != 2<<20 || cfg.MaxItems != 25 {
		t.Errorf("sizes %+v", cfg)
	}
	if strings.Join(st.Roots, "|") != "~/Projects|/srv/data" {
		t.Errorf("roots %v", st.Roots)
	}
	if len(st.Exclude) != 1 || st.Exclude[0] != "~/Projects/keep # forever" {
		t.Errorf("a # inside quotes must survive: %v", st.Exclude)
	}
}

func TestConfigErrorsNameTheLine(t *testing.T) {
	cases := map[string]string{
		"max_risk = \"extreme\"":                  "line 1",
		"\n\nbogus = 1":                           "line 3",
		"tmp_age = \"0d\"":                        "line 1",
		"tmp_age = 7d":                            "line 1",
		"max_items = 0":                           "line 1",
		"max_items = 99999":                       "line 1",
		"max_items = many":                        "line 1",
		"journal_keep = \"lots\"":                 "line 1",
		"[section]\nmax_items = 5":                "line 1",
		"max_items = 5\nmax_items = 6":            "line 2",
		"just words":                              "line 1",
		"roots = \"~/a\"":                         "line 1",
		"roots = [\"~/a\"":                        "line 1",
		"large_size = \"999999999999999999999G\"": "line 1",
	}
	for text, want := range cases {
		_, _, err := loadCfg(t, text)
		if err == nil {
			t.Errorf("%q: expected an error", text)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %q lacks %q", text, err, want)
		}
	}
}

func TestConfigSizeCap(t *testing.T) {
	_, _, err := loadCfg(t, "# "+strings.Repeat("x", 70<<10))
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigTemplateIsValidAndInert(t *testing.T) {
	cfg, st, err := loadCfg(t, core.ConfigTemplate)
	if err != nil {
		t.Fatal(err)
	}
	def := core.DefaultConfig()
	if cfg.TmpAge != def.TmpAge || cfg.LargeSize != def.LargeSize || cfg.MaxItems != def.MaxItems || st.MaxRisk != "" || len(st.Roots) != 0 {
		t.Fatalf("template must change nothing: %+v %+v", cfg, st)
	}
	// Every commented-out line must be valid when uncommented.
	var b strings.Builder
	for _, l := range strings.Split(core.ConfigTemplate, "\n") {
		if strings.HasPrefix(l, "# ") && strings.Contains(l, " = ") {
			b.WriteString(strings.TrimPrefix(l, "# ") + "\n")
		}
	}
	if b.Len() == 0 {
		t.Fatal("template has no settings")
	}
	if _, _, err := loadCfg(t, b.String()); err != nil {
		t.Fatalf("uncommented template: %v", err)
	}
}

func TestConfigPathsHonourXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg/conf")
	if got := core.ConfigPath("/home/u"); got != "/xdg/conf/winnow/config.toml" {
		t.Errorf("got %s", got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if got := core.IgnorePath("/home/u"); got != "/home/u/.config/winnow/ignore" {
		t.Errorf("got %s", got)
	}
}

func FuzzParseConfig(f *testing.F) {
	for _, s := range []string{core.ConfigTemplate, "max_items = 5", "roots = [\"a\", \"b\"]", "x = \"#", "[", "=", "a = [\"", "\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p := filepath.Join(t.TempDir(), "c")
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Skip()
		}
		cfg := core.DefaultConfig()
		if _, err := core.LoadFileSettings(p, &cfg); err == nil {
			if cfg.MaxItems < 1 || cfg.TmpAge < 0 || cfg.LargeSize < 0 || cfg.DupMinSize < 0 {
				t.Fatalf("accepted nonsense: %+v", cfg)
			}
		}
	})
}
