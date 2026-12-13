package scanners

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

// The application scanners are inventories like the package lists: they show
// the programs on this computer so you can uninstall the ones you do not want.
// They never run unless named, nothing is selected by default.

// ------------------------------------------------------- .deb applications

type debAppsScanner struct{}

func (debAppsScanner) Info() core.Info {
	return core.Info{
		ID:          "app-deb",
		Name:        "Applications (.deb, APT and vendor repositories)",
		Description: "Desktop applications, and tools from vendors such as Docker, Microsoft or MongoDB, installed as .deb packages",
		Inventory:   true,
	}
}

// desktopEntry is what Winnow reads from a .desktop file.
type desktopEntry struct {
	path, name string
}

// readDesktopEntries lists the visible applications in /usr/share/applications.
func readDesktopEntries(env *core.Env) []desktopEntry {
	dir := env.Path("/usr/share/applications")
	files, _ := filepath.Glob(filepath.Join(dir, "*.desktop"))
	sort.Strings(files)
	var out []desktopEntry
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		e := desktopEntry{path: "/usr/share/applications/" + filepath.Base(f)}
		visible, inEntry, isApp := true, false, false
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				inEntry = line == "[Desktop Entry]"
				continue
			}
			if !inEntry {
				continue
			}
			switch {
			case strings.HasPrefix(line, "Name=") && e.name == "":
				e.name = strings.TrimSpace(strings.TrimPrefix(line, "Name="))
			case line == "NoDisplay=true" || line == "Hidden=true":
				visible = false
			case line == "Type=Application":
				isApp = true
			}
		}
		if visible && isApp && e.name != "" {
			out = append(out, e)
		}
	}
	return out
}

// desktopOwners maps package name -> display name using dpkg-query -S.
func desktopOwners(ctx context.Context, env *core.Env, entries []desktopEntry) map[string]string {
	owners := map[string]string{}
	if len(entries) == 0 {
		return owners
	}
	byPath := map[string]string{}
	args := []string{"-S"}
	for _, e := range entries {
		byPath[e.path] = e.name
		args = append(args, e.path)
	}
	// dpkg-query -S exits non-zero when a file has no owner but still
	// prints the ones that do, so the output is used either way.
	out, _ := env.Run.Run(ctx, "dpkg-query", args...)
	for _, line := range strings.Split(string(out), "\n") {
		pkgs, path, ok := strings.Cut(line, ": /")
		if !ok || strings.HasPrefix(pkgs, "diversion") {
			continue
		}
		name, ok := byPath["/"+path]
		if !ok {
			continue
		}
		pkg, _, _ := strings.Cut(strings.Split(pkgs, ", ")[0], ":") // drop :arch
		if _, dup := owners[pkg]; !dup {
			owners[pkg] = name
		}
	}
	return owners
}

func (debAppsScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("dpkg-query") || !env.Run.Has("apt-mark") {
		return nil, nil
	}
	manualOut, err := env.Run.Run(ctx, "apt-mark", "showmanual")
	if err != nil {
		return nil, fmt.Errorf("apt-mark showmanual: %w", err)
	}
	manual := map[string]bool{}
	for _, n := range strings.Fields(string(manualOut)) {
		manual[n] = true
	}
	fullOut, err := env.Run.Run(ctx, "dpkg-query", "-W", core.DpkgFullFormat)
	if err != nil {
		return nil, fmt.Errorf("listing packages: %w", err)
	}
	maint := map[string]string{}
	if out, err := env.Run.Run(ctx, "dpkg-query", "-W", core.DpkgMaintainerFormat); err == nil {
		maint = core.ParseDpkgMaintainers(string(out))
	}
	gui := desktopOwners(ctx, env, readDesktopEntries(env))

	var items []core.Item
	for _, p := range core.ParseDpkgFull(string(fullOut)) {
		if p.Status != "ii" {
			continue
		}
		if _, _, isKernel := core.ParseKernelPackage(p.Name); isKernel {
			continue
		}
		display, isGUI := gui[p.Name]
		thirdParty := maint[p.Name] != "" && !core.IsDistroMaintainer(maint[p.Name])
		// A GUI application counts however it got here. Anything else must be
		// something you (or a vendor's installer) asked for on purpose and
		// that does not come from Ubuntu's own archive.
		if !isGUI && !(manual[p.Name] && thirdParty) {
			continue
		}
		source := "It is a desktop application."
		switch {
		case isGUI && thirdParty:
			source = "It is a desktop application from a third-party vendor."
		case thirdParty:
			source = "It comes from a third-party vendor (" + maint[p.Name] + "), not from Ubuntu's own archive."
		}
		title := display
		if title == "" {
			title = p.Name
		}
		label := "package"
		if thirdParty {
			label = "third-party"
		}
		if core.ProtectedReason(p.Name, p.Essential, p.Priority) != "" {
			label = "system" // never claim a system package is third-party
		}
		it := core.Item{
			ID:         itemID("app-deb", p.Name),
			Scanner:    "app-deb",
			Title:      title,
			Size:       p.SizeKB * 1024,
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{fmt.Sprintf("%s %s · %s", p.Name, p.Version, label)},
		}
		if reason := core.ProtectedReason(p.Name, p.Essential, p.Priority); reason != "" {
			it.Risk = core.RiskHigh
			it.Explain = explain.Must("app.protected", "name", title, "pkg", p.Name, "version", p.Version, "summary", p.Summary, "reason", reason)
			it.Action = core.Action{Kind: core.ActionReportOnly}
		} else {
			it.Explain = explain.Must("app.deb", "name", title, "pkg", p.Name, "version", p.Version, "summary", p.Summary, "source", source)
			it.Action = core.Action{Kind: core.ActionPrivOp, Op: core.OpAptUninstall, Args: []string{p.Name}}
		}
		items = append(items, it)
	}
	sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title) })
	return items, nil
}

// ------------------------------------------------------------ snap apps

type snapAppsScanner struct{}

func (snapAppsScanner) Info() core.Info {
	return core.Info{
		ID:          "app-snap",
		Name:        "Applications (snap)",
		Description: "Applications installed from the Snap Store",
		Inventory:   true,
	}
}

func (snapAppsScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("snap") {
		return nil, nil
	}
	out, err := env.Run.Run(ctx, "snap", "list")
	if err != nil {
		return nil, fmt.Errorf("snap list: %w", err)
	}
	var items []core.Item
	for _, a := range core.ParseSnapApps(string(out)) {
		size := core.SizeUnknown
		if fi, err := os.Stat(env.Path(fmt.Sprintf("/var/lib/snapd/snaps/%s_%s.snap", a.Name, a.Rev))); err == nil {
			size = fi.Size()
		}
		it := core.Item{
			ID:         itemID("app-snap", a.Name),
			Scanner:    "app-snap",
			Title:      a.Name,
			Size:       size,
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{a.Version + " · " + a.Publisher},
		}
		if reason := core.SnapProtectedReason(a.Name, a.Notes); reason != "" {
			it.Risk = core.RiskHigh
			it.Explain = explain.Must("app.snap.protected", "name", a.Name, "reason", reason)
			it.Action = core.Action{Kind: core.ActionReportOnly}
		} else {
			it.Explain = explain.Must("app.snap", "name", a.Name, "version", a.Version, "publisher", a.Publisher)
			it.Action = core.Action{Kind: core.ActionPrivOp, Op: core.OpSnapRemoveApp, Args: []string{a.Name}}
		}
		items = append(items, it)
	}
	return items, nil
}

// --------------------------------------------------------- flatpak apps

type flatpakAppsScanner struct{}

func (flatpakAppsScanner) Info() core.Info {
	return core.Info{
		ID:          "app-flatpak",
		Name:        "Applications (Flatpak)",
		Description: "Applications installed with Flatpak (Flathub and others)",
		Inventory:   true,
	}
}

var flatpakIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func (flatpakAppsScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("flatpak") {
		return nil, nil
	}
	out, err := env.Run.Run(ctx, "flatpak", "list", "--app", "--columns=application,name,version")
	if err != nil {
		return nil, fmt.Errorf("flatpak list: %w", err)
	}
	var items []core.Item
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(line, "\t")
		id := strings.TrimSpace(f[0])
		if id == "" || !flatpakIDRe.MatchString(id) {
			continue
		}
		name, version := id, ""
		if len(f) > 1 && strings.TrimSpace(f[1]) != "" {
			name = strings.TrimSpace(f[1])
		}
		if len(f) > 2 {
			version = strings.TrimSpace(f[2])
		}
		size := core.SizeUnknown
		if dir := env.Path("/var/lib/flatpak/app/" + id); dirExists(dir) {
			if n, err := core.DirSize(ctx, dir); err == nil {
				size = n
			}
		}
		items = append(items, core.Item{
			ID:         itemID("app-flatpak", id),
			Scanner:    "app-flatpak",
			Title:      name,
			Size:       size,
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{strings.TrimSpace(id + " " + version)},
			Explain:    explain.Must("app.flatpak", "name", name, "appid", id, "version", version),
			Action:     core.Action{Kind: core.ActionCommand, Cmd: []string{"flatpak", "uninstall", "-y", id}},
		})
	}
	sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title) })
	return items, nil
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// ------------------------------------------------------ application caches

type appCacheScanner struct{}

func (appCacheScanner) Info() core.Info {
	return core.Info{
		ID:          "appcache",
		Name:        "App data caches (VS Code, Slack, Flatpak, Snap...)",
		Description: "Disposable cache and log folders that Electron, Flatpak and Snap apps keep outside ~/.cache",
	}
}

// profileDirs are the places inside an application folder that can hold
// their own cache folders (Chromium keeps one per profile).
func profileDirs(appDir string) []string {
	dirs := []string{appDir}
	entries, _ := os.ReadDir(appDir)
	for _, e := range entries {
		if e.IsDir() && (e.Name() == "Default" || strings.HasPrefix(e.Name(), "Profile ")) {
			dirs = append(dirs, filepath.Join(appDir, e.Name()))
		}
	}
	return dirs
}

func (appCacheScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	add := func(key, title, where string, paths []string, contents bool) {
		var total int64
		var existing []string
		for _, p := range paths {
			if env.Excluded(p) {
				continue
			}
			n, _ := core.DirSize(ctx, p)
			total += n
			existing = append(existing, p)
		}
		if total < minCacheSize || len(existing) == 0 {
			return
		}
		items = append(items, core.Item{
			ID:         itemID("appcache", key),
			Scanner:    "appcache",
			Title:      title,
			Path:       existing[0],
			Size:       total,
			Risk:       core.RiskLow,
			Reversible: true,
			Detail:     existing,
			Explain:    explain.Must("appcache", "name", title, "where", where, "size", core.FormatSize(total)),
			Action:     core.Action{Kind: core.ActionDeletePath, Paths: existing, Contents: contents, Permanent: true},
		})
	}

	// Electron / Chromium apps: ~/.config/<App>/{Cache,GPUCache,CachedData,...}
	cfg := filepath.Join(env.Home, ".config")
	apps, _ := os.ReadDir(cfg)
	for _, a := range apps {
		if err := ctx.Err(); err != nil {
			return items, err
		}
		if !a.IsDir() {
			continue
		}
		appDir := filepath.Join(cfg, a.Name())
		var paths []string
		for _, base := range profileDirs(appDir) {
			entries, _ := os.ReadDir(base)
			for _, e := range entries {
				if e.IsDir() && core.ConfigCacheDirs[e.Name()] {
					paths = append(paths, filepath.Join(base, e.Name()))
				}
			}
			// Chromium keeps service worker caches one level deeper.
			sw := filepath.Join(base, "Service Worker")
			subs, _ := os.ReadDir(sw)
			for _, e := range subs {
				if e.IsDir() && core.ConfigCacheDirs[e.Name()] {
					paths = append(paths, filepath.Join(sw, e.Name()))
				}
			}
		}
		add("config:"+a.Name(), a.Name(), "folders in ~/.config/"+a.Name(), paths, false)
	}

	// Flatpak apps: ~/.var/app/<id>/cache
	flat, _ := os.ReadDir(filepath.Join(env.Home, ".var", "app"))
	for _, a := range flat {
		if !a.IsDir() {
			continue
		}
		c := filepath.Join(env.Home, ".var", "app", a.Name(), "cache")
		if dirExists(c) {
			add("flatpak:"+a.Name(), a.Name()+" (Flatpak)", "the cache folder of this Flatpak app", []string{c}, true)
		}
	}

	// Snap apps: ~/snap/<name>/common/.cache
	snaps, _ := os.ReadDir(filepath.Join(env.Home, "snap"))
	for _, a := range snaps {
		if !a.IsDir() {
			continue
		}
		c := filepath.Join(env.Home, "snap", a.Name(), "common", ".cache")
		if dirExists(c) {
			add("snap:"+a.Name(), a.Name()+" (Snap)", "the cache folder of this snap", []string{c}, true)
		}
	}
	return capItems(items, env.Cfg.MaxItems), nil
}
