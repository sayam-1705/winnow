package scanners

import (
	"context"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

// Whatever a package manager prints, the commands Winnow builds from it
// must only ever carry a well-formed package name, never an option or shell
// text.
func assertSafeCommands(t *testing.T, items []core.Item, prefix int) {
	t.Helper()
	for _, it := range items {
		if it.Action.Kind != core.ActionCommand {
			continue
		}
		for _, a := range it.Action.Cmd[prefix:] {
			if a == "" || strings.HasPrefix(a, "-") || strings.ContainsAny(a, " \t\n;|&$`'\"\\<>(){}*?") {
				t.Fatalf("unsafe argument %q in %v", a, it.Action.Cmd)
			}
		}
		if it.Explain.What == "" {
			t.Fatalf("item %q has no explanation", it.Title)
		}
	}
}

func FuzzNpmScanner(f *testing.F) {
	f.Add(`{"dependencies":{"typescript":{"version":"5.0.0"}}}`)
	f.Add(`{"dependencies":{"-g":{"version":"1"},"a b":{"version":"1"},"@s/x;y":{}}}`)
	f.Add(`{"dependencies":{"--prefix=/":{}}}`)
	f.Fuzz(func(t *testing.T, out string) {
		env, fr := testutil.NewEnv(t)
		fr.On("npm root -g", env.Home).OnBoth("npm ls -g --depth=0 --json", out, nil)
		items, _ := (npmScanner{}).Scan(context.Background(), env)
		assertSafeCommands(t, items, 3) // npm uninstall -g <name>
	})
}

func FuzzPnpmScanner(f *testing.F) {
	f.Add(`[{"dependencies":{"eslint":{"version":"9"}}}]`)
	f.Add(`[{"dependencies":{"--x":{}}},null,{"dependencies":null}]`)
	f.Fuzz(func(t *testing.T, out string) {
		env, fr := testutil.NewEnv(t)
		fr.On("pnpm root -g", env.Home).OnBoth("pnpm ls -g --depth=0 --json", out, nil)
		items, _ := (pnpmScanner{}).Scan(context.Background(), env)
		assertSafeCommands(t, items, 3)
	})
}

func FuzzPipScanner(f *testing.F) {
	f.Add(`[{"name":"requests","version":"1"}]`)
	f.Add(`[{"name":"--index-url=http://evil","version":"1"},{"name":"a;b"},{"name":""}]`)
	f.Fuzz(func(t *testing.T, out string) {
		env, fr := testutil.NewEnv(t)
		fr.On("python3 -m pip list --user --format=json", out)
		items, _ := (pipScanner{}).Scan(context.Background(), env)
		assertSafeCommands(t, items, 7) // python3 -m pip uninstall -y --break-system-packages <name>
	})
}

func FuzzFlatpakAppsScanner(f *testing.F) {
	f.Add("org.gimp.GIMP\tGIMP\t2.10\n")
	f.Add("-y\tx\ty\n--installation=x\n;rm\t\t\n")
	f.Fuzz(func(t *testing.T, out string) {
		env, fr := testutil.NewEnv(t)
		fr.On("flatpak list --app --columns=application,name,version", out)
		items, _ := (flatpakAppsScanner{}).Scan(context.Background(), env)
		assertSafeCommands(t, items, 3) // flatpak uninstall -y <id>
	})
}

func FuzzSnapAppsScanner(f *testing.F) {
	f.Add("Name Version Rev Tracking Publisher Notes\nfirefox 1 2 latest x -\n")
	f.Fuzz(func(t *testing.T, out string) {
		env, fr := testutil.NewEnv(t)
		fr.On("snap list", out)
		items, _ := (snapAppsScanner{}).Scan(context.Background(), env)
		for _, it := range items {
			if it.Action.Kind == core.ActionPrivOp && (len(it.Action.Args) != 1 || it.Action.Op != core.OpSnapRemoveApp) {
				t.Fatalf("bad snap action %+v", it.Action)
			}
		}
	})
}
