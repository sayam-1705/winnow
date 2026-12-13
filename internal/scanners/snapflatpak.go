package scanners

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

type snapScanner struct{}

func (snapScanner) Info() core.Info {
	return core.Info{
		ID:          "snap",
		Name:        "Snap packages",
		Description: "Disabled old snap revisions and the snapd download cache",
	}
}

type snapRev struct{ Name, Rev string }

// parseSnapList returns the disabled revisions from `snap list --all`.
func parseSnapList(out string) []snapRev {
	var revs []snapRev
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] == "Name" {
			continue
		}
		if strings.Contains(f[len(f)-1], "disabled") {
			revs = append(revs, snapRev{Name: f[0], Rev: f[2]})
		}
	}
	return revs
}

func (snapScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	var firstErr error
	if env.Run.Has("snap") {
		out, err := env.Run.Run(ctx, "snap", "list", "--all")
		if err != nil {
			firstErr = fmt.Errorf("snap list: %w", err)
		}
		for _, r := range parseSnapList(string(out)) {
			var size int64 = core.SizeUnknown
			file := env.Path(fmt.Sprintf("/var/lib/snapd/snaps/%s_%s.snap", r.Name, r.Rev))
			if fi, err := os.Stat(file); err == nil {
				size = fi.Size()
			}
			items = append(items, core.Item{
				ID:         itemID("snap", r.Name+"@"+r.Rev),
				Scanner:    "snap",
				Title:      fmt.Sprintf("%s (old revision %s)", r.Name, r.Rev),
				Size:       size,
				Risk:       core.RiskLow,
				Reversible: true,
				Explain:    explain.Must("snap.old", "name", r.Name, "rev", r.Rev),
				Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpSnapRemoveRev, Args: []string{r.Name, r.Rev}},
			})
		}
	}

	cacheDir := env.Path("/var/lib/snapd/cache")
	if entries, err := os.ReadDir(cacheDir); err == nil {
		var paths []string
		var total int64
		for _, e := range entries {
			if len(paths) >= 400 {
				break
			}
			p := filepath.Join(cacheDir, e.Name())
			if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
				paths = append(paths, p)
				total += fi.Size()
			}
		}
		if len(paths) > 0 && total > 0 {
			items = append(items, core.Item{
				ID:         itemID("snap", "cache"),
				Scanner:    "snap",
				Title:      "snapd download cache",
				Path:       cacheDir,
				Size:       total,
				Risk:       core.RiskLow,
				Reversible: true,
				Explain:    explain.Must("snap.cache"),
				Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpDeleteSystemPath, Args: paths},
			})
		}
	}
	return items, firstErr
}

type flatpakScanner struct{}

func (flatpakScanner) Info() core.Info {
	return core.Info{
		ID:          "flatpak",
		Name:        "Flatpak runtimes",
		Description: "Runtimes and extensions no Flatpak app uses",
	}
}

var flatpakRowRe = regexp.MustCompile(`^\s*\d+\.\s+(\S+)\s+(\S+)`)

// parseFlatpakUnused extracts "id branch" rows from the table printed by
// `flatpak uninstall --unused --assumeno`.
func parseFlatpakUnused(out string) []string {
	if strings.Contains(out, "Nothing unused") {
		return nil
	}
	var refs []string
	for _, line := range strings.Split(out, "\n") {
		if m := flatpakRowRe.FindStringSubmatch(line); m != nil {
			refs = append(refs, m[1]+" "+m[2])
		}
	}
	return refs
}

func (flatpakScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("flatpak") {
		return nil, nil
	}
	// --assumeno prints what would be removed and then declines. flatpak
	// exits non-zero when it declines, so the exit status is ignored when
	// there is output to read.
	out, err := env.Run.Run(ctx, "flatpak", "uninstall", "--unused", "--assumeno")
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("flatpak: %w", err)
	}
	refs := parseFlatpakUnused(string(out))
	if len(refs) == 0 {
		return nil, nil
	}
	return []core.Item{{
		ID:         itemID("flatpak", "unused"),
		Scanner:    "flatpak",
		Title:      fmt.Sprintf("%d unused Flatpak runtimes", len(refs)),
		Size:       core.SizeUnknown,
		Risk:       core.RiskLow,
		Reversible: true,
		Explain:    explain.Must("flatpak.unused"),
		Detail:     refs,
		Action:     core.Action{Kind: core.ActionCommand, Cmd: []string{"flatpak", "uninstall", "--unused", "-y"}},
	}}, nil
}
