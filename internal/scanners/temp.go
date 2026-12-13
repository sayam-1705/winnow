package scanners

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

type tempScanner struct{}

func (tempScanner) Info() core.Info {
	return core.Info{
		ID:          "temp",
		Name:        "Temporary files",
		Description: "Old files and folders you own in /tmp and /var/tmp",
	}
}

var tmpSkipPrefixes = []string{
	"systemd-private-", "snap-private-tmp", ".X11-unix", ".ICE-unix",
	".font-unix", ".XIM-unix", ".Test-unix", "ssh-", "tracker-",
}

func skipTmpName(name string) bool {
	for _, p := range tmpSkipPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (tempScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	cutoff := env.Now().Add(-env.Cfg.TmpAge)
	for _, dir := range []string{"/tmp", "/var/tmp"} {
		base := env.Path(dir)
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return items, err
			}
			if skipTmpName(e.Name()) {
				continue
			}
			p := filepath.Join(base, e.Name())
			fi, err := os.Lstat(p)
			if err != nil {
				continue
			}
			if fi.Mode()&(os.ModeSocket|os.ModeNamedPipe|os.ModeDevice|os.ModeCharDevice) != 0 {
				continue
			}
			if env.UID != 0 && core.OwnerUID(fi) != env.UID {
				continue
			}
			newest := fi.ModTime()
			if fi.IsDir() {
				if n, err := core.NewestMTime(ctx, p); err == nil && n.After(newest) {
					newest = n
				}
			}
			if newest.After(cutoff) || env.Excluded(p) {
				continue
			}
			size, _ := core.DirSize(ctx, p)
			age := core.FormatAge(env.Now().Sub(newest))
			items = append(items, core.Item{
				ID:         itemID("temp", p),
				Scanner:    "temp",
				Title:      e.Name(),
				Path:       p,
				Size:       size,
				Risk:       core.RiskLow,
				Reversible: false,
				Explain:    explain.Must("temp.entry", "name", e.Name(), "tmpdir", dir, "age", age),
				Action:     core.Action{Kind: core.ActionDeletePath, Path: p, Permanent: true},
			})
		}
	}
	return capItems(items, env.Cfg.MaxItems), nil
}
