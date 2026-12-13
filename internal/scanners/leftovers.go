package scanners

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

// leftoversScanner finds settings and data folders of well-known
// applications that are no longer installed. It only looks at the curated
// core.AppDataTable, and only when it can positively tell the app is gone:
// if any package list cannot be read, it reports an error instead of guessing.
type leftoversScanner struct{}

func (leftoversScanner) Info() core.Info {
	return core.Info{
		ID:          "leftovers",
		Name:        "Leftover app data (apps you uninstalled)",
		Description: "Settings and data folders of known apps (VS Code, Chrome, Slack, Docker Desktop...) that are no longer installed",
	}
}

func (leftoversScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("dpkg-query") {
		return nil, nil
	}
	out, err := env.Run.Run(ctx, "dpkg-query", "-W", core.DpkgFullFormat)
	if err != nil {
		return nil, fmt.Errorf("cannot read the installed packages, so nothing is offered: %w", err)
	}
	debs := map[string]bool{}
	for _, p := range core.ParseDpkgFull(string(out)) {
		if len(p.Status) >= 2 && (p.Status[1] == 'i' || p.Status[0] == 'h') {
			debs[p.Name] = true
		}
	}
	snaps := map[string]bool{}
	if env.Run.Has("snap") {
		out, err := env.Run.Run(ctx, "snap", "list")
		if err != nil {
			return nil, fmt.Errorf("cannot read the installed snaps, so nothing is offered: %w", err)
		}
		for _, a := range core.ParseSnapApps(string(out)) {
			snaps[a.Name] = true
		}
	}
	flats := map[string]bool{}
	if env.Run.Has("flatpak") {
		out, err := env.Run.Run(ctx, "flatpak", "list", "--app", "--columns=application")
		if err != nil {
			return nil, fmt.Errorf("cannot read the installed Flatpaks, so nothing is offered: %w", err)
		}
		for _, l := range strings.Split(string(out), "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				flats[f[0]] = true
			}
		}
	}
	binDirs := []string{
		env.Path("/usr/bin"), env.Path("/usr/local/bin"), env.Path("/snap/bin"),
		filepath.Join(env.Home, ".local", "bin"),
	}

	var items []core.Item
	for _, app := range core.AppDataTable {
		if err := ctx.Err(); err != nil {
			return items, err
		}
		if appStillInstalled(app, debs, snaps, flats, binDirs, env) {
			continue
		}
		var paths []string
		var total int64
		for _, rel := range app.Paths {
			p := filepath.Join(env.Home, rel)
			if st, err := os.Lstat(p); err != nil || !st.IsDir() || env.Excluded(p) {
				continue
			}
			n, _ := core.DirSize(ctx, p)
			total += n
			paths = append(paths, p)
		}
		if len(paths) == 0 {
			continue
		}
		where := strings.Join(relNames(env.Home, paths), ", ")
		items = append(items, core.Item{
			ID:         itemID("leftovers", app.Name),
			Scanner:    "leftovers",
			Title:      app.Name + " (not installed)",
			Path:       paths[0],
			Size:       total,
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     paths,
			Explain:    explain.Must("leftovers", "name", app.Name, "where", where, "size", core.FormatSize(total)),
			// Not permanent: the folders go to the Trash so this can be undone.
			Action: core.Action{Kind: core.ActionDeletePath, Paths: paths, AppData: true},
		})
	}
	return capItems(items, env.Cfg.MaxItems), nil
}

func appStillInstalled(app core.AppData, debs, snaps, flats map[string]bool, binDirs []string, env *core.Env) bool {
	for _, d := range app.Debs {
		if debs[d] {
			return true
		}
	}
	for _, s := range app.Snaps {
		if snaps[s] {
			return true
		}
	}
	for _, f := range app.Flatpaks {
		if flats[f] {
			return true
		}
	}
	for _, b := range app.Bins {
		for _, dir := range binDirs {
			if _, err := os.Lstat(filepath.Join(dir, b)); err == nil {
				return true
			}
		}
	}
	// Manual installs (tarballs, vendor scripts) usually live in /opt.
	opt, _ := os.ReadDir(env.Path("/opt"))
	for _, e := range opt {
		n := strings.ToLower(e.Name())
		key := strings.ToLower(strings.ReplaceAll(app.Name, " ", ""))
		first := strings.ToLower(strings.Fields(app.Name)[0])
		if n == key || n == first || strings.HasPrefix(n, first+"-") {
			return true
		}
		for _, pre := range app.Opt {
			if strings.HasPrefix(n, pre) {
				return true
			}
		}
	}
	return false
}

func relNames(home string, paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		if r, err := filepath.Rel(home, p); err == nil {
			out[i] = "~/" + r
		} else {
			out[i] = p
		}
	}
	return out
}
