package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

func appsHarness(t *testing.T) (*harness, *testutil.FakeRunner) {
	t.Helper()
	h := newHarness(t, false, "")
	fr := h.env.Run.(*testutil.FakeRunner)
	apps := h.env.Path("/usr/share/applications")
	if err := os.MkdirAll(apps, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(apps, "code.desktop"), []byte("[Desktop Entry]\nType=Application\nName=Visual Studio Code\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fr.On("apt-mark showmanual", "docker-ce\n")
	fr.On("dpkg-query -W "+core.DpkgFullFormat,
		"ii |code|1.95.0|350000|no|optional|Code editing\nii |docker-ce|5:29|110000|no|optional|Docker engine\n")
	fr.On("dpkg-query -W "+core.DpkgMaintainerFormat,
		"ii |code|Microsoft Corporation <x@microsoft.com>\nii |docker-ce|Docker <support@docker.com>\n")
	fr.On("dpkg-query -S /usr/share/applications/code.desktop", "code: /usr/share/applications/code.desktop\n")
	fr.On("flatpak list --app --columns=application,name,version", "org.gimp.GIMP\tGIMP\t2.10\ncom.spotify.Client\tSpotify\t1.2\n")
	fr.On("flatpak uninstall -y org.gimp.GIMP", "")
	fr.On("flatpak uninstall -y com.spotify.Client", "")
	return h, fr
}

func TestAppsCommandListsApplications(t *testing.T) {
	h, _ := appsHarness(t)
	if code := h.run("apps"); code != ExitOK {
		t.Fatalf("apps = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"app-deb", "app-flatpak", "Visual Studio Code", "docker-ce", "GIMP", "Spotify", "removable", "applications listed", "winnow clean --select"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "pkg-npm") || strings.Contains(out, "pkg-apt") {
		t.Errorf("apps must not list the package managers:\n%s", out)
	}
}

func TestAppsShortNamesFilterAndJSON(t *testing.T) {
	h, _ := appsHarness(t)
	if code := h.run("apps", "--only", "deb", "--filter", "code"); code != ExitOK {
		t.Fatal(h.err.String())
	}
	if out := h.out.String(); !strings.Contains(out, "Visual Studio Code") || strings.Contains(out, "GIMP") {
		t.Errorf("--only deb --filter code:\n%s", out)
	}
	// "snap" and "flatpak" are also cleanup scanners; in apps they mean the app lists
	if code := h.run("apps", "--only", "flatpak"); code != ExitOK || !strings.Contains(h.out.String(), "app-flatpak") {
		t.Errorf("--only flatpak should be the app list:\n%s%s", h.out.String(), h.err.String())
	}
	ids := h.packageIDsFrom(t, "apps", "flatpak")
	if ids["GIMP"] == "" {
		t.Errorf("ids = %v", ids)
	}
}

func TestUninstallFlatpakAppBySelecting(t *testing.T) {
	h, fr := appsHarness(t)
	ids := h.packageIDsFrom(t, "apps", "flatpak")
	if code := h.run("clean", "--select", ids["GIMP"], "--dry-run"); code != ExitOK {
		t.Fatalf("dry run = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if ran(fr, "flatpak uninstall -y org.gimp.GIMP") {
		t.Fatal("a dry run must not uninstall")
	}
	if code := h.run("clean", "--select", ids["GIMP"], "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if !ran(fr, "flatpak uninstall -y org.gimp.GIMP") || ran(fr, "flatpak uninstall -y com.spotify.Client") {
		t.Errorf("only GIMP should be uninstalled: %v", fr.Calls)
	}
}

func (h *harness) packageIDsFrom(t *testing.T, cmd, only string) map[string]string {
	t.Helper()
	if code := h.run(cmd, "--only", only, "--json"); code != ExitOK {
		t.Fatalf("%s --json = %d\n%s%s", cmd, code, h.out.String(), h.err.String())
	}
	return titleIDs(t, h.out.Bytes())
}

func TestAllInApplications(t *testing.T) {
	h, fr := appsHarness(t)
	if code := h.run("clean", "--all-in", "app-flatpak", "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if !ran(fr, "flatpak uninstall -y org.gimp.GIMP") || !ran(fr, "flatpak uninstall -y com.spotify.Client") {
		t.Errorf("--all-in app-flatpak should uninstall every flatpak app: %v", fr.Calls)
	}
}

func TestPlainCleanNeverUninstallsApplications(t *testing.T) {
	h, fr := appsHarness(t)
	// a plain clean, even with the app lists named and every risk allowed
	h.run("clean", "--only", "app-deb,app-flatpak", "--max-risk", "high", "--yes")
	h.run("clean", "--max-risk", "high", "--yes")
	for _, c := range fr.Calls {
		// "flatpak uninstall --unused --assumeno" is the cleanup scanner's read-only check
		if strings.Contains(c, "uninstall -y") || (strings.Contains(c, "apt-get") && !strings.Contains(c, " -s ")) {
			t.Errorf("an application was uninstalled without being picked: %s", c)
		}
	}
}

func TestPlainCleanRemovesAppCachesButKeepsSettings(t *testing.T) {
	h, _ := appsHarness(t)
	cache := filepath.Join(h.env.Home, ".config/Code/Cache")
	settings := filepath.Join(h.env.Home, ".config/Code/User/settings.json")
	testutil.WriteFile(t, filepath.Join(cache, "f"), 2<<20, testutil.DaysAgo(3))
	testutil.WriteFile(t, settings, 100, testutil.DaysAgo(3))
	if code := h.run("clean", "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	if exists(cache) {
		t.Errorf("the app cache should be removed:\n%s", h.out.String())
	}
	if !exists(settings) {
		t.Error("settings must survive")
	}
}

func TestUninstallPlanShowsEverythingThatGoesWithTheApp(t *testing.T) {
	h, _ := appsHarness(t)
	prev := h.app.NewEngine
	h.app.NewEngine = func(cfg core.Config) (*core.Engine, error) {
		e, err := prev(cfg)
		e.Priv = cascadePriv{}
		return e, err
	}
	ids := h.packageIDsFrom(t, "apps", "deb")
	if code := h.run("clean", "--select", ids["Visual Studio Code"], "--dry-run"); code != ExitOK {
		t.Fatalf("code %d\n%s%s", code, h.out.String(), h.err.String())
	}
	out := h.out.String()
	if !strings.Contains(out, "apt-uninstall code") || !strings.Contains(out, "also removes other packages") {
		t.Errorf("the plan must show the command and the cascade:\n%s", out)
	}
}

func TestRestoreHintAndLogReinstall(t *testing.T) {
	h, _ := appsHarness(t)
	if code := h.run("log", "--reinstall"); code != ExitOK || !strings.Contains(h.out.String(), "Nothing to reinstall") {
		t.Fatalf("empty log: %d %q", code, h.out.String())
	}
	ids := h.packageIDsFrom(t, "apps", "flatpak")
	if code := h.run("clean", "--select", ids["GIMP"]+","+ids["Spotify"], "--yes"); code != ExitOK {
		t.Fatalf("clean = %d\n%s%s", code, h.out.String(), h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"To put back what you removed", "flatpak install org.gimp.GIMP", "flatpak install com.spotify.Client", "winnow log --reinstall"} {
		if !strings.Contains(out, want) {
			t.Errorf("clean output is missing %q:\n%s", want, out)
		}
	}
	// the same list comes back from the log, as plain commands
	if code := h.run("log", "--reinstall"); code != ExitOK {
		t.Fatal(h.err.String())
	}
	log := h.out.String()
	if !strings.Contains(log, "flatpak install org.gimp.GIMP") || !strings.Contains(log, "flatpak install com.spotify.Client") || !strings.HasPrefix(log, "# ") {
		t.Errorf("log --reinstall:\n%s", log)
	}
	if code := h.run("log", "--reinstall", "--since", "1d"); code != ExitOK || !strings.Contains(h.out.String(), "org.gimp.GIMP") {
		t.Errorf("a recent removal belongs in --since 1d: %s", h.out.String())
	}
	if code := h.run("log", "--reinstall", "--since", "nonsense"); code != ExitUsage {
		t.Errorf("bad --since = %d", code)
	}
	// a dry run records nothing and prints no restore hint
	h2, _ := appsHarness(t)
	ids2 := h2.packageIDsFrom(t, "apps", "flatpak")
	h2.run("clean", "--select", ids2["GIMP"], "--dry-run")
	if strings.Contains(h2.out.String(), "To put back") {
		t.Error("a dry run must not print a restore hint")
	}
}
