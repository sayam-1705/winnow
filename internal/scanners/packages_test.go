package scanners

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

func aptEnv(t *testing.T) (*core.Env, *testutil.FakeRunner) {
	env, fr := testutil.NewEnv(t)
	fr.On("apt-mark showmanual", "htop\nvlc\nbash\nubuntu-desktop\nlinux-image-6.8.0-45-generic\nghost\n")
	fr.On("dpkg-query -W "+core.DpkgFullFormat,
		"ii |htop|3.3.0|430|no|optional|interactive process viewer\n"+
			"ii |vlc|3.0.20|9000|no|optional|media player\n"+
			"ii |libvlc5|3.0.20|900|no|optional|auto-installed library\n"+
			"ii |bash|5.2|1500|yes|required|GNU shell\n"+
			"ii |ubuntu-desktop|1.5|10|no|optional|desktop meta package\n"+
			"ii |linux-image-6.8.0-45-generic|6.8|14000|no|optional|kernel\n"+
			"rc |ghost|1.0|5|no|optional|removed but configured\n")
	return env, fr
}

func TestAptPackagesScanner(t *testing.T) {
	env, _ := aptEnv(t)
	items := scan(t, aptPackagesScanner{}, env)
	assertExplained(t, items)

	if find(items, "libvlc5") != nil {
		t.Error("auto-installed packages are not listed, only ones you installed yourself")
	}
	if find(items, "ghost") != nil {
		t.Error("packages that are not fully installed must not be listed")
	}
	if find(items, "linux-image") != nil {
		t.Error("versioned kernel packages belong to the kernels scanner")
	}
	htop := find(items, "htop")
	if htop == nil {
		t.Fatalf("htop missing: %+v", items)
	}
	if htop.Action.Kind != core.ActionPrivOp || htop.Action.Op != core.OpAptRemove || strings.Join(htop.Action.Args, ",") != "htop" {
		t.Errorf("htop action = %+v", htop.Action)
	}
	if htop.Size != 430*1024 || htop.Risk != core.RiskMedium || htop.DefaultSelected() {
		t.Errorf("htop = size %d risk %s selected %v", htop.Size, htop.Risk, htop.DefaultSelected())
	}
	if !strings.Contains(htop.Detail[0], "3.3.0") || !strings.Contains(htop.Detail[0], "process viewer") {
		t.Errorf("detail = %v", htop.Detail)
	}
	for _, name := range []string{"bash", "ubuntu-desktop"} {
		it := find(items, name)
		if it == nil {
			t.Fatalf("%s should still be listed, as report-only", name)
		}
		if it.Action.Kind != core.ActionReportOnly || it.Risk != core.RiskHigh {
			t.Errorf("%s must be protected and report-only: %+v", name, it)
		}
	}
}

func TestAptPackagesNeedsTools(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	if items := scan(t, aptPackagesScanner{}, env); len(items) != 0 {
		t.Errorf("without apt tools there is nothing to list: %+v", items)
	}
	env, fr := testutil.NewEnv(t)
	fr.On("apt-mark showmanual", "x").OnErr("dpkg-query -W "+core.DpkgFullFormat, errors.New("boom"))
	if _, err := (aptPackagesScanner{}).Scan(context.Background(), env); err == nil {
		t.Error("a failing dpkg-query must be reported")
	}
}

// byTitle finds an item by its exact title.
func byTitle(items []core.Item, title string) *core.Item {
	for i := range items {
		if items[i].Title == title {
			return &items[i]
		}
	}
	return nil
}

// withWritable overrides the "can I write to the npm root" check.
func withWritable(t *testing.T, ok bool) {
	t.Helper()
	old := userWritable
	userWritable = func(string) bool { return ok }
	t.Cleanup(func() { userWritable = old })
}

const npmJSON = `{"dependencies":{
 "npm":{"version":"10.9.0"},
 "corepack":{"version":"0.29.0"},
 "typescript":{"version":"5.6.3"},
 "@angular/cli":{"version":"18.2.0"},
 "evil;rm -rf":{"version":"1.0.0"}}}`

func TestNpmScanner(t *testing.T) {
	withWritable(t, true)
	env, fr := testutil.NewEnv(t)
	root := filepath.Join(env.Home, ".npm-global", "lib", "node_modules")
	testutil.WriteFile(t, filepath.Join(root, "typescript", "lib.js"), 4096, testutil.DaysAgo(3))
	fr.On("npm root -g", root+"\n")
	// npm ls exits non-zero for harmless problems; the output must still be used
	fr.OnBoth("npm ls -g --depth=0 --json", npmJSON, errors.New("exit status 1"))

	items := scan(t, npmScanner{}, env)
	assertExplained(t, items)
	if len(items) != 4 {
		t.Fatalf("want 4 items (the invalid name is skipped), got %d: %+v", len(items), items)
	}
	ts := find(items, "typescript")
	if ts == nil || ts.Size < 4096 {
		t.Fatalf("typescript = %+v", ts)
	}
	if strings.Join(ts.Action.Cmd, " ") != "npm uninstall -g typescript" || ts.Action.Kind != core.ActionCommand {
		t.Errorf("typescript action = %+v", ts.Action)
	}
	ng := find(items, "@angular/cli")
	if ng == nil || strings.Join(ng.Action.Cmd, " ") != "npm uninstall -g @angular/cli" {
		t.Errorf("scoped package action = %+v", ng)
	}
	for _, name := range []string{"npm", "corepack"} {
		it := byTitle(items, name)
		if it == nil || it.Action.Kind != core.ActionReportOnly || it.Risk != core.RiskHigh {
			t.Errorf("%s must be report-only: %+v", name, it)
		}
	}
	if find(items, "evil") != nil {
		t.Error("a package name with shell characters must be skipped")
	}
}

func TestNpmScannerSystemPrefixIsReportOnly(t *testing.T) {
	withWritable(t, false)
	env, fr := testutil.NewEnv(t)
	fr.On("npm root -g", "/usr/lib/node_modules\n")
	fr.On("npm ls -g --depth=0 --json", `{"dependencies":{"typescript":{"version":"5.6.3"}}}`)
	items := scan(t, npmScanner{}, env)
	assertExplained(t, items)
	if len(items) != 1 || items[0].Action.Kind != core.ActionReportOnly {
		t.Fatalf("a root-owned prefix must be report-only: %+v", items)
	}
	if !strings.Contains(items[0].Explain.What+items[0].Explain.Why+items[0].Explain.IfRemoved+items[0].Explain.Undo, "sudo") {
		t.Errorf("the explanation should say how to remove it with sudo: %+v", items[0].Explain)
	}
}

func TestNpmScannerFailures(t *testing.T) {
	withWritable(t, true)
	env, _ := testutil.NewEnv(t)
	if items := scan(t, npmScanner{}, env); len(items) != 0 {
		t.Errorf("without npm there is nothing to list: %+v", items)
	}
	env, fr := testutil.NewEnv(t)
	fr.On("npm root -g", "/x").OnErr("npm ls -g --depth=0 --json", errors.New("exit status 1"))
	if _, err := (npmScanner{}).Scan(context.Background(), env); err == nil {
		t.Error("an npm failure with no output must be reported")
	}
	env, fr = testutil.NewEnv(t)
	fr.On("npm root -g", "/x").On("npm ls -g --depth=0 --json", "not json")
	if _, err := (npmScanner{}).Scan(context.Background(), env); err == nil {
		t.Error("unreadable output must be reported")
	}
}

func TestPnpmScanner(t *testing.T) {
	withWritable(t, true)
	env, fr := testutil.NewEnv(t)
	root := filepath.Join(env.Home, ".local", "share", "pnpm", "global", "5", "node_modules")
	testutil.WriteFile(t, filepath.Join(root, "eslint", "index.js"), 2048, testutil.DaysAgo(3))
	fr.On("pnpm root -g", root)
	fr.On("pnpm ls -g --depth=0 --json", `[{"path":"x","dependencies":{"eslint":{"version":"9.1.0"},"@scope/tool":{"version":"1.0.0"},"bad name":{"version":"1"}}}]`)
	items := scan(t, pnpmScanner{}, env)
	assertExplained(t, items)
	if len(items) != 2 {
		t.Fatalf("want 2 items, got %+v", items)
	}
	e := find(items, "eslint")
	if e == nil || strings.Join(e.Action.Cmd, " ") != "pnpm remove -g eslint" || e.Size < 2048 {
		t.Errorf("eslint = %+v", e)
	}
	if e.DefaultSelected() {
		t.Error("package items are never selected by default")
	}

	withWritable(t, false)
	items = scan(t, pnpmScanner{}, env)
	for _, it := range items {
		if it.Action.Kind != core.ActionReportOnly {
			t.Errorf("non-writable pnpm root must be report-only: %+v", it)
		}
	}
}

func TestPipScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("python3 -m pip list --user --format=json",
		`[{"name":"requests","version":"2.32.3"},{"name":"Black","version":"24.8.0"},{"name":"pip","version":"24.2"},{"name":"bad;name","version":"1"}]`)
	items := scan(t, pipScanner{}, env)
	assertExplained(t, items)
	if len(items) != 3 {
		t.Fatalf("want 3 items, got %+v", items)
	}
	if items[0].Title != "Black" {
		t.Errorf("items should be sorted by name, got %s first", items[0].Title)
	}
	r := find(items, "requests")
	want := "python3 -m pip uninstall -y --break-system-packages requests"
	if r == nil || strings.Join(r.Action.Cmd, " ") != want {
		t.Errorf("requests action = %+v", r)
	}
	if r.Size != core.SizeUnknown {
		t.Errorf("pip sizes are unknown, got %d", r.Size)
	}
	pip := byTitle(items, "pip")
	if pip == nil || pip.Action.Kind != core.ActionReportOnly {
		t.Errorf("pip itself must be report-only: %+v", pip)
	}
}

func TestPipScannerWithoutPip(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.OnErr("python3 -m pip list --user --format=json", errors.New("/usr/bin/python3: No module named pip"))
	items, err := (pipScanner{}).Scan(context.Background(), env)
	if err != nil || len(items) != 0 {
		t.Errorf("missing pip is not an error: %v %v", items, err)
	}
	env, fr = testutil.NewEnv(t)
	fr.OnErr("python3 -m pip list --user --format=json", errors.New("segfault"))
	if _, err := (pipScanner{}).Scan(context.Background(), env); err == nil {
		t.Error("other failures must be reported")
	}
}
