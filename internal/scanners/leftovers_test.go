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

func leftoversEnv(t *testing.T) (*core.Env, *testutil.FakeRunner) {
	t.Helper()
	env, fr := testutil.NewEnv(t)
	fr.On("dpkg-query -W "+core.DpkgFullFormat, "ii |vlc|3.0|9000|no|optional|player\nrc |slack-desktop|4.0|0|no|optional|old config\n")
	for _, rel := range []string{".config/Code/User", ".vscode/extensions", ".config/Slack/storage", ".config/vlc", ".docker/desktop", ".docker/config", ".config/google-chrome/Default"} {
		writeText(t, filepath.Join(env.Home, rel, "f.bin"), strings.Repeat("x", 2048))
	}
	return env, fr
}

func leftoverTitles(items []core.Item) []string {
	var t []string
	for _, i := range items {
		t = append(t, i.Title)
	}
	return t
}

func TestLeftoversFindsOnlyUninstalledApps(t *testing.T) {
	env, _ := leftoversEnv(t)
	items, err := leftoversScanner{}.Scan(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(leftoverTitles(items), "|")
	for _, want := range []string{"Visual Studio Code (not installed)", "Slack (not installed)", "Docker Desktop (not installed)", "Google Chrome (not installed)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "VLC") {
		t.Errorf("VLC is installed and must not be offered: %s", got)
	}
	for _, it := range items {
		if it.Risk != core.RiskMedium || it.DefaultSelected() {
			t.Errorf("%s must be medium risk and never preselected", it.Title)
		}
		if it.Action.Permanent {
			t.Errorf("%s must go to the Trash by default", it.Title)
		}
		if !strings.Contains(it.Explain.IfRemoved, "AppImage") {
			t.Errorf("explanation must warn about manual installs: %q", it.Explain.IfRemoved)
		}
	}
}

func TestLeftoversDockerDesktopNeverTouchesDockerConfig(t *testing.T) {
	env, _ := leftoversEnv(t)
	items, _ := leftoversScanner{}.Scan(context.Background(), env)
	for _, it := range items {
		if strings.HasPrefix(it.Title, "Docker Desktop") {
			for _, p := range it.Action.Paths {
				if p != filepath.Join(env.Home, ".docker", "desktop") {
					t.Errorf("unexpected path %s", p)
				}
			}
			return
		}
	}
	t.Fatal("Docker Desktop leftovers not found")
}

func TestLeftoversAppIsKeptWhenInstalledAnyWay(t *testing.T) {
	cases := map[string]func(env *core.Env, fr *testutil.FakeRunner){
		"deb": func(env *core.Env, fr *testutil.FakeRunner) {
			fr.On("dpkg-query -W "+core.DpkgFullFormat, "ii |code|1|1|no|optional|x\n")
		},
		"snap": func(env *core.Env, fr *testutil.FakeRunner) {
			fr.On("snap list", "Name Version Rev Tracking Publisher Notes\ncode 1.9 1 latest/stable vscode** classic\n")
		},
		"flatpak": func(env *core.Env, fr *testutil.FakeRunner) {
			fr.On("flatpak list --app --columns=application", "com.visualstudio.code\n")
		},
		"binary": func(env *core.Env, fr *testutil.FakeRunner) {
			os.MkdirAll(env.Path("/usr/local/bin"), 0o755)
			os.WriteFile(filepath.Join(env.Path("/usr/local/bin"), "code"), []byte("#!/bin/sh\n"), 0o755)
		},
		"opt": func(env *core.Env, fr *testutil.FakeRunner) { os.MkdirAll(env.Path("/opt/VSCode-linux-x64"), 0o755) },
	}
	for name, setup := range cases {
		env, fr := leftoversEnv(t)
		setup(env, fr)
		items, err := leftoversScanner{}.Scan(context.Background(), env)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, it := range items {
			if strings.HasPrefix(it.Title, "Visual Studio Code") {
				t.Errorf("%s: VS Code looks installed, its data must not be offered", name)
			}
		}
	}
}

func TestLeftoversReportsInsteadOfGuessing(t *testing.T) {
	env, fr := leftoversEnv(t)
	fr.OnErr("dpkg-query -W "+core.DpkgFullFormat, errors.New("dpkg is locked"))
	items, err := leftoversScanner{}.Scan(context.Background(), env)
	if err == nil || len(items) != 0 {
		t.Fatalf("a failed package query must offer nothing: %v %v", items, err)
	}
	env2, fr2 := leftoversEnv(t)
	fr2.On("snap list", "")
	fr2.OnErr("snap list", errors.New("snapd not responding"))
	if _, err := (leftoversScanner{}).Scan(context.Background(), env2); err == nil {
		t.Error("a failed snap query must stop the scan")
	}
}

func TestLeftoversWithoutDpkgIsEmpty(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	items, err := leftoversScanner{}.Scan(context.Background(), env)
	if err != nil || len(items) != 0 {
		t.Fatalf("%v %v", items, err)
	}
}

func TestLeftoversPassTheGuardButOtherConfigStaysProtected(t *testing.T) {
	env, _ := leftoversEnv(t)
	g := core.NewGuard(env.Root, env.Home)
	items, _ := leftoversScanner{}.Scan(context.Background(), env)
	for _, it := range items {
		for _, p := range it.Action.Paths {
			if err := g.CheckAppData(p); err != nil {
				t.Errorf("%s: guard refused a curated folder: %v", it.Title, err)
			}
			if p == filepath.Join(env.Home, ".config", "Code") || p == filepath.Join(env.Home, ".config", "Slack") {
				if err := g.Check(p); err == nil {
					t.Errorf("%s: an ordinary action must not be allowed to delete it", p)
				}
			}
		}
	}
	for _, rel := range []string{".config", ".config/gcloud", ".config/Code/../gcloud", ".config/Codex", ".config/autostart", ".config/google-chrome-extra", ".ssh", ".docker/config.json"} {
		p := filepath.Join(env.Home, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.MkdirAll(p, 0o755)
		if rel == ".docker/config.json" {
			continue // outside protected trees; only the scanner decides about it
		}
		if err := g.Check(p); err == nil {
			t.Errorf("%s must stay protected", rel)
		}
		if err := g.CheckAppData(p); err == nil {
			t.Errorf("%s must stay protected even for leftover cleanups", rel)
		}
	}
}

func FuzzLeftoversPaths(f *testing.F) {
	f.Add("/home/u", "/home/u/.config/Code")
	f.Add("/home/u", "/home/u/.config/../.ssh")
	f.Fuzz(func(t *testing.T, home, path string) {
		if core.IsAppDataPath(home, path) {
			clean := filepath.Clean(path)
			if strings.Contains(clean, "..") {
				t.Fatalf("a cleaned path must not climb: %q", clean)
			}
			if !strings.HasPrefix(clean, filepath.Join(home, ".config")+string(filepath.Separator)) {
				t.Fatalf("%q is outside ~/.config", clean)
			}
		}
	})
}
