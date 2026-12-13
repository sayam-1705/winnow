package scanners

import (
	"context"
	"os"
	"path/filepath"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

type adminScanner struct{}

func (adminScanner) Info() core.Info {
	return core.Info{
		ID:          "admin",
		Name:        "System files (report only)",
		Description: "Manually installed software in /opt, /var/backups and large /var/cache folders. Winnow only reports these.",
	}
}

const bigVarCache = 50 << 20

func (adminScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	report := core.Action{Kind: core.ActionReportOnly}

	// Software in /opt that no package owns.
	opt := env.Path("/opt")
	if entries, err := os.ReadDir(opt); err == nil {
		for _, e := range entries {
			p := filepath.Join(opt, e.Name())
			if _, err := env.Run.Run(ctx, "dpkg", "-S", p); err == nil {
				continue // owned by a package, apt manages it
			}
			size, _ := core.DirSize(ctx, p)
			items = append(items, core.Item{
				ID:      itemID("admin", "opt:"+p),
				Scanner: "admin",
				Title:   "/opt/" + e.Name() + " (not from a package)",
				Path:    p,
				Size:    size,
				Risk:    core.RiskHigh,
				Explain: explain.Must("admin.opt", "name", e.Name()),
				Action:  report,
			})
		}
	}

	// Automatic system backups.
	if size, err := core.DirSize(ctx, env.Path("/var/backups")); err == nil && size >= 5<<20 {
		items = append(items, core.Item{
			ID:      itemID("admin", "backups"),
			Scanner: "admin",
			Title:   "/var/backups",
			Path:    env.Path("/var/backups"),
			Size:    size,
			Risk:    core.RiskHigh,
			Explain: explain.Must("admin.backups", "name", "backup files"),
			Action:  report,
		})
	}

	// Large cache folders that Winnow has no safe rule for.
	varCache := env.Path("/var/cache")
	if entries, err := os.ReadDir(varCache); err == nil {
		for _, e := range entries {
			if !e.IsDir() || e.Name() == "apt" {
				continue
			}
			p := filepath.Join(varCache, e.Name())
			size, _ := core.DirSize(ctx, p)
			if size < bigVarCache {
				continue
			}
			items = append(items, core.Item{
				ID:      itemID("admin", "varcache:"+e.Name()),
				Scanner: "admin",
				Title:   "/var/cache/" + e.Name(),
				Path:    p,
				Size:    size,
				Risk:    core.RiskHigh,
				Explain: explain.Must("admin.varcache", "name", e.Name(), "size", core.FormatSize(size)),
				Action:  report,
			})
		}
	}
	return capItems(items, env.Cfg.MaxItems), nil
}
