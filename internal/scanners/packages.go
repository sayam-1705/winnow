package scanners

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

// The package scanners are *inventories*: they list what you installed on
// purpose so you can remove what you no longer want. They never run unless
// named, nothing is selected by default, and every removal is explicit.

// userWritable reports whether the current user can modify dir. Tests
// replace it.
var userWritable = func(dir string) bool { return syscall.Access(dir, 2) == nil }

var (
	npmNameRe = regexp.MustCompile(`^(@[A-Za-z0-9][A-Za-z0-9._-]*/)?[A-Za-z0-9][A-Za-z0-9._-]*$`)
	pipNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func pkgSize(ctx context.Context, dir string) int64 {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return core.SizeUnknown
	}
	n, err := core.DirSize(ctx, real)
	if err != nil {
		return core.SizeUnknown
	}
	return n
}

// ----------------------------------------------------------------- apt

type aptPackagesScanner struct{}

func (aptPackagesScanner) Info() core.Info {
	return core.Info{
		ID:          "pkg-apt",
		Name:        "APT packages you installed",
		Description: "Packages installed with apt that are marked as manually installed",
		Inventory:   true,
	}
}

func (aptPackagesScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("dpkg-query") || !env.Run.Has("apt-mark") {
		return nil, nil
	}
	manualOut, err := env.Run.Run(ctx, "apt-mark", "showmanual")
	if err != nil {
		return nil, fmt.Errorf("apt-mark showmanual: %w", err)
	}
	manual := map[string]bool{}
	for _, name := range strings.Fields(string(manualOut)) {
		manual[name] = true
	}
	out, err := env.Run.Run(ctx, "dpkg-query", "-W", core.DpkgFullFormat)
	if err != nil {
		return nil, fmt.Errorf("listing packages: %w", err)
	}

	var items []core.Item
	for _, p := range core.ParseDpkgFull(string(out)) {
		if p.Status != "ii" || !manual[p.Name] {
			continue
		}
		// Versioned kernel packages have their own scanner.
		if _, _, isKernel := core.ParseKernelPackage(p.Name); isKernel {
			continue
		}
		size := p.SizeKB * 1024
		it := core.Item{
			ID:         itemID("pkg-apt", p.Name),
			Scanner:    "pkg-apt",
			Title:      p.Name,
			Size:       size,
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{p.Version + " - " + p.Summary},
		}
		if reason := core.ProtectedReason(p.Name, p.Essential, p.Priority); reason != "" {
			it.Risk = core.RiskHigh
			it.Explain = explain.Must("pkg.protected", "name", p.Name, "version", p.Version, "summary", p.Summary, "reason", reason)
			it.Action = core.Action{Kind: core.ActionReportOnly}
			it.Detail = append(it.Detail, "Protected: "+reason)
		} else {
			it.Explain = explain.Must("pkg.apt", "name", p.Name, "version", p.Version, "summary", p.Summary)
			it.Action = core.Action{Kind: core.ActionPrivOp, Op: core.OpAptRemove, Args: []string{p.Name}}
		}
		items = append(items, it)
	}
	return items, nil
}

// ----------------------------------------------------------------- npm

type npmScanner struct{}

func (npmScanner) Info() core.Info {
	return core.Info{
		ID:          "pkg-npm",
		Name:        "npm global packages",
		Description: "Packages installed with npm install -g",
		Inventory:   true,
	}
}

type npmLs struct {
	Dependencies map[string]struct {
		Version string `json:"version"`
	} `json:"dependencies"`
}

func (npmScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("npm") {
		return nil, nil
	}
	rootOut, err := env.Run.Run(ctx, "npm", "root", "-g")
	if err != nil {
		return nil, fmt.Errorf("npm root -g: %w", err)
	}
	root := strings.TrimSpace(string(rootOut))
	// npm ls exits non-zero for harmless problems such as extraneous
	// packages, so the output is used whenever it parses.
	out, runErr := env.Run.Run(ctx, "npm", "ls", "-g", "--depth=0", "--json")
	var ls npmLs
	if jerr := json.Unmarshal(out, &ls); jerr != nil {
		if runErr != nil {
			return nil, fmt.Errorf("npm ls -g: %w", runErr)
		}
		return nil, fmt.Errorf("npm ls -g: unreadable output: %w", jerr)
	}
	canWrite := userWritable(root)

	names := make([]string, 0, len(ls.Dependencies))
	for n := range ls.Dependencies {
		names = append(names, n)
	}
	sort.Strings(names)

	var items []core.Item
	for _, name := range names {
		if !npmNameRe.MatchString(name) {
			continue
		}
		version := ls.Dependencies[name].Version
		it := core.Item{
			ID:         itemID("pkg-npm", name),
			Scanner:    "pkg-npm",
			Title:      name,
			Path:       filepath.Join(root, name),
			Size:       pkgSize(ctx, filepath.Join(root, name)),
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{version},
		}
		switch {
		case name == "npm" || name == "corepack":
			it.Risk = core.RiskHigh
			it.Explain = explain.Must("pkg.node", "name", name, "version", version)
			it.Action = core.Action{Kind: core.ActionReportOnly}
		case !canWrite:
			it.Explain = explain.Must("pkg.npm.admin", "name", name, "version", version, "root", root)
			it.Action = core.Action{Kind: core.ActionReportOnly}
		default:
			it.Explain = explain.Must("pkg.npm", "name", name, "version", version, "root", root)
			it.Action = core.Action{Kind: core.ActionCommand, Cmd: []string{"npm", "uninstall", "-g", name}}
		}
		items = append(items, it)
	}
	return items, nil
}

// ---------------------------------------------------------------- pnpm

type pnpmScanner struct{}

func (pnpmScanner) Info() core.Info {
	return core.Info{
		ID:          "pkg-pnpm",
		Name:        "pnpm global packages",
		Description: "Packages installed with pnpm add -g",
		Inventory:   true,
	}
}

type pnpmLsEntry struct {
	Dependencies map[string]struct {
		Version string `json:"version"`
	} `json:"dependencies"`
}

func (pnpmScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("pnpm") {
		return nil, nil
	}
	rootOut, err := env.Run.Run(ctx, "pnpm", "root", "-g")
	if err != nil {
		return nil, fmt.Errorf("pnpm root -g: %w", err)
	}
	root := strings.TrimSpace(string(rootOut))
	out, runErr := env.Run.Run(ctx, "pnpm", "ls", "-g", "--depth=0", "--json")
	var entries []pnpmLsEntry
	if jerr := json.Unmarshal(out, &entries); jerr != nil {
		if runErr != nil {
			return nil, fmt.Errorf("pnpm ls -g: %w", runErr)
		}
		return nil, fmt.Errorf("pnpm ls -g: unreadable output: %w", jerr)
	}
	versions := map[string]string{}
	for _, e := range entries {
		for name, d := range e.Dependencies {
			versions[name] = d.Version
		}
	}
	names := make([]string, 0, len(versions))
	for n := range versions {
		names = append(names, n)
	}
	sort.Strings(names)

	canWrite := userWritable(root)
	var items []core.Item
	for _, name := range names {
		if !npmNameRe.MatchString(name) {
			continue
		}
		version := versions[name]
		it := core.Item{
			ID:         itemID("pkg-pnpm", name),
			Scanner:    "pkg-pnpm",
			Title:      name,
			Path:       filepath.Join(root, name),
			Size:       pkgSize(ctx, filepath.Join(root, name)),
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{version},
		}
		if canWrite {
			it.Explain = explain.Must("pkg.pnpm", "name", name, "version", version, "root", root)
			it.Action = core.Action{Kind: core.ActionCommand, Cmd: []string{"pnpm", "remove", "-g", name}}
		} else {
			it.Explain = explain.Must("pkg.npm.admin", "name", name, "version", version, "root", root)
			it.Action = core.Action{Kind: core.ActionReportOnly}
		}
		items = append(items, it)
	}
	return items, nil
}

// ----------------------------------------------------------------- pip

type pipScanner struct{}

func (pipScanner) Info() core.Info {
	return core.Info{
		ID:          "pkg-pip",
		Name:        "Python packages (pip --user)",
		Description: "Python packages installed for your user with pip; APT's python3-* packages and virtual environments are not included",
		Inventory:   true,
	}
}

type pipPkg struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func (pipScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("python3") {
		return nil, nil
	}
	out, err := env.Run.Run(ctx, "python3", "-m", "pip", "list", "--user", "--format=json")
	if err != nil {
		if strings.Contains(err.Error(), "No module named pip") {
			return nil, nil // pip is simply not installed
		}
		return nil, fmt.Errorf("pip list --user: %w", err)
	}
	var pkgs []pipPkg
	if err := json.Unmarshal(out, &pkgs); err != nil {
		return nil, fmt.Errorf("pip list --user: unreadable output: %w", err)
	}
	sort.Slice(pkgs, func(i, j int) bool { return strings.ToLower(pkgs[i].Name) < strings.ToLower(pkgs[j].Name) })

	var items []core.Item
	for _, p := range pkgs {
		if !pipNameRe.MatchString(p.Name) {
			continue
		}
		it := core.Item{
			ID:         itemID("pkg-pip", strings.ToLower(p.Name)),
			Scanner:    "pkg-pip",
			Title:      p.Name,
			Size:       core.SizeUnknown,
			Risk:       core.RiskMedium,
			Reversible: true,
			Detail:     []string{p.Version},
		}
		if strings.EqualFold(p.Name, "pip") {
			it.Risk = core.RiskHigh
			it.Explain = explain.Must("pkg.pip.core", "name", p.Name, "version", p.Version)
			it.Action = core.Action{Kind: core.ActionReportOnly}
		} else {
			it.Explain = explain.Must("pkg.pip", "name", p.Name, "version", p.Version)
			// Ubuntu 24.04+ marks the system Python as externally managed, which
			// makes pip refuse to change even the user site unless told to.
			it.Action = core.Action{Kind: core.ActionCommand,
				Cmd: []string{"python3", "-m", "pip", "uninstall", "-y", "--break-system-packages", p.Name}}
		}
		items = append(items, it)
	}
	return items, nil
}
