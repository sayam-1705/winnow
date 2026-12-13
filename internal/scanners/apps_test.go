package scanners

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func desktop(name string, extra ...string) string {
	return "[Desktop Entry]\nType=Application\nName=" + name + "\nName[de]=Deutsch\n" + strings.Join(extra, "\n") + "\n[Desktop Action x]\nName=Not the app name\n"
}

func appsEnv(t *testing.T) (*core.Env, *testutil.FakeRunner) {
	env, fr := testutil.NewEnv(t)
	apps := env.Path("/usr/share/applications")
	writeText(t, filepath.Join(apps, "code.desktop"), desktop("Visual Studio Code"))
	writeText(t, filepath.Join(apps, "vlc.desktop"), desktop("VLC media player"))
	writeText(t, filepath.Join(apps, "hidden.desktop"), desktop("Hidden Thing", "NoDisplay=true"))
	writeText(t, filepath.Join(apps, "nautilus.desktop"), desktop("Files"))
	writeText(t, filepath.Join(apps, "link.desktop"), "[Desktop Entry]\nType=Link\nName=A link\n")
	fr.On("apt-mark showmanual", "docker-ce\nmongodb-org\nhtop\nvlc\n")
	fr.On("dpkg-query -W "+core.DpkgFullFormat,
		"ii |code|1.95.0|350000|no|optional|Code editing. Redefined.\n"+
			"ii |vlc|3.0.20|9000|no|optional|media player\n"+
			"ii |nautilus|46|3000|no|optional|file manager\n"+
			"ii |docker-ce|5:29.1|110000|no|optional|Docker engine\n"+
			"ii |mongodb-org|8.0.1|10|no|optional|MongoDB metapackage\n"+
			"ii |mongodb-org-server|8.0.1|90000|no|optional|MongoDB server (installed as a dependency)\n"+
			"ii |htop|3.3|430|no|optional|process viewer\n"+
			"ii |linux-image-6.8.0-45-generic|6.8|14000|no|optional|kernel\n")
	fr.On("dpkg-query -W "+core.DpkgMaintainerFormat,
		"ii |code|Microsoft Corporation <vscode-linux@microsoft.com>\n"+
			"ii |vlc|Ubuntu Developers <ubuntu-devel-discuss@lists.ubuntu.com>\n"+
			"ii |nautilus|Ubuntu Developers <ubuntu-devel-discuss@lists.ubuntu.com>\n"+
			"ii |docker-ce|Docker <support@docker.com>\n"+
			"ii |mongodb-org|MongoDB Inc. <packaging@mongodb.com>\n"+
			"ii |mongodb-org-server|MongoDB Inc. <packaging@mongodb.com>\n"+
			"ii |htop|Ubuntu Developers <ubuntu-devel-discuss@lists.ubuntu.com>\n")
	fr.OnBoth("dpkg-query -S /usr/share/applications/code.desktop /usr/share/applications/nautilus.desktop /usr/share/applications/vlc.desktop",
		"code: /usr/share/applications/code.desktop\nnautilus: /usr/share/applications/nautilus.desktop\nvlc, vlc-plugin-base: /usr/share/applications/vlc.desktop\n",
		errors.New("exit status 1"))
	return env, fr
}

func TestDebAppsScanner(t *testing.T) {
	env, _ := appsEnv(t)
	items := scan(t, debAppsScanner{}, env)
	assertExplained(t, items)

	byPkg := func(pkg string) *core.Item {
		for i := range items {
			if strings.HasPrefix(items[i].Detail[0], pkg+" ") {
				return &items[i]
			}
		}
		return nil
	}
	code := byPkg("code")
	if code == nil || code.Title != "Visual Studio Code" {
		t.Fatalf("VS Code should be listed under its application name: %+v", items)
	}
	if code.Action.Kind != core.ActionPrivOp || code.Action.Op != core.OpAptUninstall || strings.Join(code.Action.Args, ",") != "code" {
		t.Errorf("code action = %+v", code.Action)
	}
	if !strings.Contains(code.Detail[0], "third-party") || code.Size != 350000*1024 || code.DefaultSelected() {
		t.Errorf("code = %+v", code)
	}
	if vlc := byPkg("vlc"); vlc == nil || vlc.Title != "VLC media player" || strings.Contains(vlc.Detail[0], "third-party") {
		t.Errorf("vlc = %+v", vlc)
	}
	if d := byPkg("docker-ce"); d == nil || d.Title != "docker-ce" || d.Action.Op != core.OpAptUninstall {
		t.Errorf("a vendor tool without a desktop file is listed by package name: %+v", d)
	}
	if m := byPkg("mongodb-org"); m == nil {
		t.Error("mongodb-org (vendor, manually installed) must be listed")
	}
	// not applications: auto-installed vendor dependency, distro CLI tool, kernels
	for _, pkg := range []string{"mongodb-org-server", "htop", "linux-image"} {
		if byPkg(pkg) != nil {
			t.Errorf("%s must not be listed as an application", pkg)
		}
	}
	for _, it := range items {
		if strings.Contains(it.Title, "Hidden Thing") || strings.Contains(it.Title, "A link") || strings.Contains(it.Title, "Not the app name") {
			t.Errorf("hidden or non-application entries must be skipped: %s", it.Title)
		}
	}
	// the desktop's file manager is part of the system and must not be offered for removal
	if n := byPkg("nautilus"); n != nil && n.Action.Kind != core.ActionReportOnly && core.ProtectedReason("nautilus", "no", "optional") != "" {
		t.Errorf("protected app offered for removal: %+v", n)
	}
	for i := 1; i < len(items); i++ {
		if strings.ToLower(items[i-1].Title) > strings.ToLower(items[i].Title) {
			t.Errorf("apps should be sorted by name: %s before %s", items[i-1].Title, items[i].Title)
		}
	}
}

func TestDebAppsProtectedSystemApp(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	writeText(t, filepath.Join(env.Path("/usr/share/applications"), "gnome-shell.desktop"), desktop("GNOME Shell"))
	fr.On("apt-mark showmanual", "")
	fr.On("dpkg-query -W "+core.DpkgFullFormat, "ii |gnome-shell|46|9000|no|optional|desktop shell\n")
	fr.On("dpkg-query -W "+core.DpkgMaintainerFormat, "ii |gnome-shell|Ubuntu Developers <x@y>\n")
	fr.On("dpkg-query -S /usr/share/applications/gnome-shell.desktop", "gnome-shell: /usr/share/applications/gnome-shell.desktop\n")
	items := scan(t, debAppsScanner{}, env)
	assertExplained(t, items)
	if len(items) != 1 || items[0].Action.Kind != core.ActionReportOnly || items[0].Risk != core.RiskHigh {
		t.Errorf("system components must be report-only: %+v", items)
	}
}

func TestDebAppsNeedsTools(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	if items := scan(t, debAppsScanner{}, env); len(items) != 0 {
		t.Errorf("%+v", items)
	}
}

func TestSnapAppsScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	testutil.WriteFile(t, env.Path("/var/lib/snapd/snaps/firefox_3836.snap"), 5000, testutil.DaysAgo(5))
	fr.On("snap list", `Name      Version   Rev   Tracking       Publisher   Notes
core22    20240111  1380  latest/stable  canonical✓  base
snapd     2.62      1111  latest/stable  canonical✓  snapd
gnome-42-2204 0+git 176   latest/stable  canonical✓  -
firefox   125.0     3836  latest/stable  mozilla✓    -
vlc       3.0.20    3777  latest/stable  videolan✓   -
`)
	items := scan(t, snapAppsScanner{}, env)
	assertExplained(t, items)
	if len(items) != 5 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	ff := byTitle(items, "firefox")
	if ff == nil || ff.Size != 5000 || ff.Action.Op != core.OpSnapRemoveApp || strings.Join(ff.Action.Args, ",") != "firefox" {
		t.Errorf("firefox = %+v", ff)
	}
	if vlc := byTitle(items, "vlc"); vlc == nil || vlc.Size != core.SizeUnknown {
		t.Errorf("vlc = %+v", vlc)
	}
	for _, name := range []string{"core22", "snapd", "gnome-42-2204"} {
		if it := byTitle(items, name); it == nil || it.Action.Kind != core.ActionReportOnly {
			t.Errorf("%s must be report-only: %+v", name, it)
		}
	}
	env, _ = testutil.NewEnv(t)
	if items := scan(t, snapAppsScanner{}, env); len(items) != 0 {
		t.Error("no snap, nothing to list")
	}
}

func TestFlatpakAppsScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	testutil.WriteFile(t, env.Path("/var/lib/flatpak/app/org.mozilla.firefox/x/files/bin"), 3000, testutil.DaysAgo(5))
	fr.On("flatpak list --app --columns=application,name,version",
		"org.mozilla.firefox\tFirefox\t125.0\ncom.spotify.Client\tSpotify\t1.2\nbad id;rm\tEvil\t1\n\n")
	items := scan(t, flatpakAppsScanner{}, env)
	assertExplained(t, items)
	if len(items) != 2 {
		t.Fatalf("want 2 apps (invalid id skipped), got %+v", items)
	}
	ff := byTitle(items, "Firefox")
	if ff == nil || strings.Join(ff.Action.Cmd, " ") != "flatpak uninstall -y org.mozilla.firefox" || ff.Size < 3000 {
		t.Errorf("firefox = %+v", ff)
	}
	if sp := byTitle(items, "Spotify"); sp == nil || sp.Size != core.SizeUnknown {
		t.Errorf("spotify = %+v", sp)
	}
}

func TestAppCacheScanner(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	h := env.Home
	old := testutil.DaysAgo(30)
	// VS Code: caches and (must be left alone) user data
	testutil.WriteFile(t, filepath.Join(h, ".config/Code/Cache/Cache_Data/f1"), 600<<10, old)
	testutil.WriteFile(t, filepath.Join(h, ".config/Code/CachedData/abc/js"), 700<<10, old)
	testutil.WriteFile(t, filepath.Join(h, ".config/Code/User/settings.json"), 4000, old)
	testutil.WriteFile(t, filepath.Join(h, ".config/Code/Local Storage/leveldb/x"), 4000<<10, old)
	// Chromium style profile + service worker cache
	testutil.WriteFile(t, filepath.Join(h, ".config/Slack/Default/GPUCache/g"), 800<<10, old)
	testutil.WriteFile(t, filepath.Join(h, ".config/Slack/Service Worker/CacheStorage/c"), 800<<10, old)
	testutil.WriteFile(t, filepath.Join(h, ".config/Slack/Cookies"), 4000<<10, old)
	// too small to bother
	testutil.WriteFile(t, filepath.Join(h, ".config/tiny/Cache/f"), 100, old)
	// Flatpak and snap app caches
	testutil.WriteFile(t, filepath.Join(h, ".var/app/org.gimp.GIMP/cache/thumb"), 2<<20, old)
	testutil.WriteFile(t, filepath.Join(h, ".var/app/org.gimp.GIMP/config/prefs"), 2<<20, old)
	testutil.WriteFile(t, filepath.Join(h, "snap/spotify/common/.cache/x"), 2<<20, old)

	items := scan(t, appCacheScanner{}, env)
	assertExplained(t, items)
	if len(items) != 4 {
		var titles []string
		for _, it := range items {
			titles = append(titles, it.Title)
		}
		t.Fatalf("want Code, Slack, GIMP and spotify, got %v", titles)
	}
	guard := core.NewGuard(env.Root, env.Home)
	for _, it := range items {
		if it.Risk != core.RiskLow || !it.DefaultSelected() || it.Action.Kind != core.ActionDeletePath || !it.Action.Permanent {
			t.Errorf("%s should be a low-risk, preselected, permanent delete: %+v", it.Title, it)
		}
		paths := it.Action.Paths
		if len(paths) == 0 {
			t.Errorf("%s has no paths", it.Title)
		}
		for _, p := range paths {
			var err error
			if it.Action.Contents {
				err = guard.CheckContents(p)
			} else {
				err = guard.Check(p)
			}
			if err != nil {
				t.Errorf("%s: path %s is refused by the safety guard: %v", it.Title, p, err)
			}
			if strings.Contains(p, "User") || strings.Contains(p, "Local Storage") || strings.HasSuffix(p, "Cookies") || strings.Contains(p, "/config") {
				t.Errorf("%s: personal data must never be listed: %s", it.Title, p)
			}
		}
	}
	code := byTitle(items, "Code")
	if code == nil || len(code.Action.Paths) != 2 || code.Size < (1300<<10) {
		t.Errorf("Code should bundle Cache and CachedData: %+v", code)
	}
	if slack := byTitle(items, "Slack"); slack == nil || len(slack.Action.Paths) != 2 {
		t.Errorf("Slack should include its profile and service worker caches: %+v", slack)
	}
	if byTitle(items, "tiny") != nil {
		t.Error("tiny caches are not worth listing")
	}
	if g := byTitle(items, "org.gimp.GIMP (Flatpak)"); g == nil || !g.Action.Contents {
		t.Errorf("flatpak caches are emptied, not removed: %+v", g)
	}
}

func TestAppCacheScannerRespectsExclude(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	testutil.WriteFile(t, filepath.Join(env.Home, ".config/Code/Cache/f"), 2<<20, testutil.DaysAgo(3))
	env.Cfg.Exclude = []string{filepath.Join(env.Home, ".config/Code")}
	if items := scan(t, appCacheScanner{}, env); len(items) != 0 {
		t.Errorf("excluded folders must be left alone: %+v", items)
	}
}

func TestAppCacheEndToEndDeletion(t *testing.T) {
	// through the real engine and guard: caches are removed, settings survive
	env, _ := testutil.NewEnv(t)
	cache := filepath.Join(env.Home, ".config/Code/Cache")
	settings := filepath.Join(env.Home, ".config/Code/User/settings.json")
	testutil.WriteFile(t, filepath.Join(cache, "f"), 2<<20, testutil.DaysAgo(3))
	testutil.WriteFile(t, settings, 100, testutil.DaysAgo(3))
	items := scan(t, appCacheScanner{}, env)
	eng := &core.Engine{Env: env, Guard: core.NewGuard(env.Root, env.Home), Scanners: All(),
		Log: core.NewActionLog(filepath.Join(env.Root, "log.jsonl"))}
	out := eng.Execute(context.Background(), items, core.ExecOptions{})
	if len(out) != 1 || out[0].Status != core.StatusOK {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Error("the cache folder should be gone")
	}
	if _, err := os.Stat(settings); err != nil {
		t.Error("settings must survive")
	}
}
