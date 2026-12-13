package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

// pkgHarness fakes npm and pip, returning the harness and the fake runner.
func pkgHarness(t *testing.T) (*harness, *testutil.FakeRunner) {
	t.Helper()
	h := newHarness(t, false, "")
	fr := h.env.Run.(*testutil.FakeRunner)
	root := filepath.Join(h.env.Home, ".npm-global", "lib", "node_modules")
	testutil.WriteFile(t, filepath.Join(root, "typescript", "index.js"), 1000, testutil.DaysAgo(2))
	testutil.WriteFile(t, filepath.Join(root, "npm", "index.js"), 1000, testutil.DaysAgo(2))
	fr.On("npm root -g", root)
	fr.On("npm ls -g --depth=0 --json", `{"dependencies":{"typescript":{"version":"5.6.3"},"npm":{"version":"10.9.0"}}}`)
	fr.On("python3 -m pip list --user --format=json", `[{"name":"requests","version":"2.32.3"},{"name":"black","version":"24.8.0"},{"name":"pip","version":"24.2"}]`)
	fr.On("npm uninstall -g typescript", "")
	fr.On("python3 -m pip uninstall -y --break-system-packages requests", "")
	fr.On("python3 -m pip uninstall -y --break-system-packages black", "")
	return h, fr
}

func (h *harness) packageIDs(t *testing.T, only string) map[string]string {
	t.Helper()
	return h.packageIDsFrom(t, "packages", only)
}

func titleIDs(t *testing.T, data []byte) map[string]string {
	t.Helper()
	var res []struct {
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("bad JSON: %v\n%s", err, data)
	}
	ids := map[string]string{}
	for _, r := range res {
		for _, it := range r.Items {
			ids[it.Title] = it.ID
		}
	}
	return ids
}

func ran(fr *testutil.FakeRunner, cmd string) bool {
	for _, c := range fr.Calls {
		if c == cmd {
			return true
		}
	}
	return false
}

func TestPackagesCommandListsEverything(t *testing.T) {
	h, _ := pkgHarness(t)
	if code := h.run("packages"); code != ExitOK {
		t.Fatalf("packages = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"pkg-npm", "pkg-pip", "pkg-apt", "pkg-pnpm", "typescript", "requests", "black", "removable", "keep", "winnow clean --select", "--all-in"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
}

func TestPackagesShortNamesAndFilter(t *testing.T) {
	h, _ := pkgHarness(t)
	if code := h.run("packages", "--only", "npm"); code != ExitOK {
		t.Fatal(h.err.String())
	}
	if out := h.out.String(); !strings.Contains(out, "typescript") || strings.Contains(out, "requests") {
		t.Errorf("--only npm should list only npm packages:\n%s", out)
	}
	if code := h.run("packages", "--only", "pip", "--filter", "REQ"); code != ExitOK {
		t.Fatal(h.err.String())
	}
	if out := h.out.String(); !strings.Contains(out, "requests") || strings.Contains(out, "black") {
		t.Errorf("--filter should match case-insensitively and narrow the list:\n%s", out)
	}
	if code := h.run("packages", "--only", "gem"); code != ExitUsage {
		t.Errorf("an unknown scanner is a usage error, got %d", code)
	}
}

func TestPackagesShortNameApt(t *testing.T) {
	h, fr := pkgHarness(t)
	fr.On("apt-mark showmanual", "htop\n")
	fr.On("dpkg-query -W -f=${db:Status-Abbrev}|${Package}|${Version}|${Installed-Size}|${Essential}|${Priority}|${binary:Summary}\n",
		"ii |htop|3.3.0|430|no|optional|process viewer\n")
	if code := h.run("packages", "--only", "apt"); code != ExitOK {
		t.Fatalf("code %d: %s", code, h.err.String())
	}
	out := h.out.String()
	if !strings.Contains(out, "pkg-apt") || !strings.Contains(out, "htop") {
		t.Errorf("'apt' in the packages command must mean the package list pkg-apt:\n%s", out)
	}
}

func TestPackagesJSON(t *testing.T) {
	h, _ := pkgHarness(t)
	ids := h.packageIDs(t, "npm,pip")
	for _, name := range []string{"typescript", "npm", "requests", "black", "pip"} {
		if ids[name] == "" {
			t.Errorf("%s missing from the JSON list: %v", name, ids)
		}
	}
}

func TestCleanNeverSelectsPackagesByDefault(t *testing.T) {
	h, fr := pkgHarness(t)
	// Even when the package list is named, a plain clean must not remove anything.
	code := h.run("clean", "--only", "pkg-npm,pkg-pip", "--max-risk", "high", "--yes")
	if code != ExitOK {
		t.Fatalf("code %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if !strings.Contains(h.out.String(), "Nothing to clean") || !strings.Contains(h.err.String(), "never cleaned in bulk") {
		t.Errorf("expected the bulk-clean note:\nout=%s\nerr=%s", h.out.String(), h.err.String())
	}
	for _, c := range fr.Calls {
		if strings.Contains(c, "uninstall") {
			t.Errorf("a package was removed without being picked: %s", c)
		}
	}
	// A full default clean does not even list them.
	fr.Calls = nil
	h.run("clean", "--yes")
	for _, c := range fr.Calls {
		if strings.Contains(c, "npm ls") || strings.Contains(c, "pip list") {
			t.Errorf("default clean must not run package inventories: %s", c)
		}
	}
}

func TestCleanSelectPackage(t *testing.T) {
	h, fr := pkgHarness(t)
	ids := h.packageIDs(t, "npm")

	if code := h.run("clean", "--select", ids["typescript"], "--dry-run"); code != ExitOK {
		t.Fatalf("dry run = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if ran(fr, "npm uninstall -g typescript") {
		t.Fatal("a dry run must not uninstall anything")
	}
	if !strings.Contains(h.out.String(), "npm uninstall -g typescript") {
		t.Errorf("the plan should show the exact command:\n%s", h.out.String())
	}

	if code := h.run("clean", "--select", ids["typescript"], "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if !ran(fr, "npm uninstall -g typescript") {
		t.Errorf("typescript should have been uninstalled; calls: %v", fr.Calls)
	}
}

func TestCleanSelectRefusesProtectedPackage(t *testing.T) {
	h, fr := pkgHarness(t)
	ids := h.packageIDs(t, "npm")
	h.run("clean", "--select", ids["npm"], "--yes")
	for _, c := range fr.Calls {
		if strings.Contains(c, "uninstall") {
			t.Errorf("npm itself must never be uninstalled: %s", c)
		}
	}
}

func TestCleanAllIn(t *testing.T) {
	h, fr := pkgHarness(t)
	if code := h.run("clean", "--all-in", "pip", "--dry-run"); code != ExitOK {
		t.Fatalf("dry run = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	for _, c := range fr.Calls {
		if strings.Contains(c, "uninstall") {
			t.Fatalf("dry run uninstalled something: %s", c)
		}
	}
	if code := h.run("clean", "--all-in", "pip", "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	for _, pkg := range []string{"requests", "black"} {
		if !ran(fr, "python3 -m pip uninstall -y --break-system-packages "+pkg) {
			t.Errorf("--all-in pip should remove %s; calls: %v", pkg, fr.Calls)
		}
	}
	for _, c := range fr.Calls {
		if strings.HasSuffix(c, " pip") && strings.Contains(c, "uninstall") {
			t.Errorf("pip itself is report-only and must be left alone: %s", c)
		}
		if strings.Contains(c, "npm uninstall") {
			t.Errorf("--all-in pip must not touch npm: %s", c)
		}
	}
}

func TestCleanAllInUnknownScanner(t *testing.T) {
	h, _ := pkgHarness(t)
	if code := h.run("clean", "--all-in", "gem", "--yes"); code != ExitUsage {
		t.Errorf("unknown --all-in scanner = %d, want usage error", code)
	}
}

func TestCleanPlanShowsDependentPackages(t *testing.T) {
	h, _ := pkgHarness(t)
	// A previewer that reports a cascade, like the privileged helper does.
	prev := h.app.NewEngine
	h.app.NewEngine = func(cfg core.Config) (*core.Engine, error) {
		e, err := prev(cfg)
		e.Priv = cascadePriv{}
		return e, err
	}
	fr := h.env.Run.(*testutil.FakeRunner)
	fr.On("apt-mark showmanual", "vlc\n")
	fr.On("dpkg-query -W -f=${db:Status-Abbrev}|${Package}|${Version}|${Installed-Size}|${Essential}|${Priority}|${binary:Summary}\n",
		"ii |vlc|3.0|9000|no|optional|media player\n")
	ids := h.packageIDs(t, "apt")
	if code := h.run("clean", "--select", ids["vlc"], "--dry-run"); code != ExitOK {
		t.Fatalf("code %d\n%s%s", code, h.out.String(), h.err.String())
	}
	out := h.out.String()
	if !strings.Contains(out, "also removes other packages") || !strings.Contains(out, "vlc: This also removes 2 dependent package(s): libvlc5, vlc-data.") {
		t.Errorf("the plan must show the cascade:\n%s", out)
	}
}

type cascadePriv struct{}

func (cascadePriv) Do(context.Context, string, []string) error    { return nil }
func (cascadePriv) Check(context.Context, string, []string) error { return nil }
func (cascadePriv) Preview(context.Context, string, []string) (string, error) {
	return "This also removes 2 dependent package(s): libvlc5, vlc-data.", nil
}
