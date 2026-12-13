package scanners

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

func itoa(n int) string { return strconv.Itoa(n) }

// dpkgFormat lists every package as "<status> <name> <installed-size-KiB>".
const dpkgFormat = "-f=${db:Status-Abbrev} ${Package} ${Installed-Size}\n"

type pkgInfo struct {
	Status string
	Name   string
	SizeKB int64
}

func listPackages(ctx context.Context, env *core.Env) ([]pkgInfo, error) {
	out, err := env.Run.Run(ctx, "dpkg-query", "-W", dpkgFormat)
	if err != nil {
		return nil, fmt.Errorf("listing packages: %w", err)
	}
	var pkgs []pkgInfo
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		p := pkgInfo{Status: f[0], Name: f[1]}
		if len(f) >= 3 {
			p.SizeKB, _ = strconv.ParseInt(f[2], 10, 64)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

type aptScanner struct{}

func (aptScanner) Info() core.Info {
	return core.Info{
		ID:          "apt",
		Name:        "APT packages",
		Description: "Unneeded dependencies, the package download cache and leftover configs",
	}
}

var (
	remvRe  = regexp.MustCompile(`^Remv\s+(\S+)`)
	freedRe = regexp.MustCompile(`After this operation, ([0-9.,]+)\s*([kKMGT]?B) disk space will be freed`)
)

func (aptScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	var errs []error

	if env.Run.Has("apt-get") {
		out, err := env.Run.Run(ctx, "apt-get", "-s", "autoremove")
		if err != nil {
			errs = append(errs, fmt.Errorf("apt autoremove check: %w", err))
		} else {
			var names []string
			for _, line := range strings.Split(string(out), "\n") {
				if m := remvRe.FindStringSubmatch(line); m != nil {
					names = append(names, m[1])
				}
			}
			if len(names) > 0 {
				size := core.SizeUnknown
				if m := freedRe.FindStringSubmatch(string(out)); m != nil {
					if n, err := core.ParseSize(strings.ReplaceAll(m[1], ",", "") + m[2]); err == nil {
						size = n
					}
				}
				detail := names
				if len(detail) > 100 {
					detail = append(append([]string{}, names[:100]...), fmt.Sprintf("... and %d more", len(names)-100))
				}
				items = append(items, core.Item{
					ID:         itemID("apt", "autoremove"),
					Scanner:    "apt",
					Title:      fmt.Sprintf("%d unused packages (apt autoremove)", len(names)),
					Size:       size,
					Risk:       core.RiskMedium,
					Reversible: true,
					Explain:    explain.Must("apt.autoremove", "count", itoa(len(names))),
					Detail:     detail,
					Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpAptAutoremove},
				})
			}
		}
	}

	archives := env.Path("/var/cache/apt/archives")
	if size, err := core.DirSize(ctx, archives); err == nil && size > 0 {
		items = append(items, core.Item{
			ID:         itemID("apt", "cache"),
			Scanner:    "apt",
			Title:      "Downloaded package files",
			Path:       archives,
			Size:       size,
			Risk:       core.RiskLow,
			Reversible: true,
			Explain:    explain.Must("apt.cache"),
			Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpAptClean},
		})
	}

	if env.Run.Has("dpkg-query") {
		pkgs, err := listPackages(ctx, env)
		if err != nil {
			errs = append(errs, err)
		}
		for _, p := range pkgs {
			if p.Status != "rc" {
				continue
			}
			items = append(items, core.Item{
				ID:         itemID("apt", "rc:"+p.Name),
				Scanner:    "apt",
				Title:      "Leftover config of " + p.Name,
				Size:       core.SizeUnknown,
				Risk:       core.RiskLow,
				Reversible: true,
				Explain:    explain.Must("apt.rc", "name", p.Name),
				Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpDpkgPurgeRC, Args: []string{p.Name}},
			})
		}
	}
	var err error
	if len(errs) > 0 {
		err = errsJoin(errs)
	}
	return items, err
}

func errsJoin(errs []error) error {
	var parts []string
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	return fmt.Errorf("%s", strings.Join(parts, "; "))
}

type kernelScanner struct{}

func (kernelScanner) Info() core.Info {
	return core.Info{
		ID:          "kernels",
		Name:        "Old kernels",
		Description: "Linux kernels older than the running and newest installed one",
	}
}

func (kernelScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("dpkg-query") {
		return nil, nil
	}
	running := core.KernelBaseVersion(env.Kernel)
	if running == "" {
		return nil, fmt.Errorf("cannot determine the running kernel (%q); skipping kernel cleanup", env.Kernel)
	}
	pkgs, err := listPackages(ctx, env)
	if err != nil {
		return nil, err
	}
	byVersion := map[string][]pkgInfo{}
	for _, p := range pkgs {
		if p.Status != "ii" {
			continue
		}
		if v, _, ok := core.ParseKernelPackage(p.Name); ok {
			byVersion[v] = append(byVersion[v], p)
		}
	}
	newest := running
	for v := range byVersion {
		if core.CompareKernelVersions(v, newest) > 0 {
			newest = v
		}
	}
	var items []core.Item
	for v, ps := range byVersion {
		if v == running || v == newest {
			continue
		}
		var names []string
		var kb int64
		for _, p := range ps {
			names = append(names, p.Name)
			kb += p.SizeKB
		}
		items = append(items, core.Item{
			ID:         itemID("kernels", v),
			Scanner:    "kernels",
			Title:      "Linux kernel " + v,
			Size:       kb * 1024,
			Risk:       core.RiskMedium,
			Reversible: true,
			Explain:    explain.Must("kernel.old", "version", v),
			Detail:     names,
			Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpKernelRemove, Args: names},
		})
	}
	return capItems(items, 0), nil
}

var _ = filepath.Join
