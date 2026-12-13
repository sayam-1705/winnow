package scanners

import (
	"context"
	"os"
	"path/filepath"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

type userCacheScanner struct{}

func (userCacheScanner) Info() core.Info {
	return core.Info{
		ID:          "usercache",
		Name:        "Application caches",
		Description: "Cache folders in ~/.cache (browsers, thumbnails, apps)",
	}
}

const minCacheSize = 1 << 20

var browserCaches = map[string]bool{
	"google-chrome": true, "chromium": true, "mozilla": true,
	"BraveSoftware": true, "microsoft-edge": true, "vivaldi": true, "opera": true,
}

func (userCacheScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	base := filepath.Join(env.Home, ".cache")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, nil
	}
	devNames := devCacheNames()
	var items []core.Item
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return items, err
		}
		if !e.IsDir() || devNames[e.Name()] || e.Name() == "winnow" {
			continue
		}
		p := filepath.Join(base, e.Name())
		if env.Excluded(p) {
			continue
		}
		size, _ := core.DirSize(ctx, p)
		if size < minCacheSize {
			continue
		}
		key := "cache.user"
		switch {
		case e.Name() == "thumbnails":
			key = "cache.thumbnails"
		case browserCaches[e.Name()]:
			key = "cache.browser"
		}
		items = append(items, core.Item{
			ID:         itemID("usercache", p),
			Scanner:    "usercache",
			Title:      e.Name(),
			Path:       p,
			Size:       size,
			Risk:       core.RiskLow,
			Reversible: true,
			Explain:    explain.Must(key, "name", e.Name(), "size", core.FormatSize(size)),
			Action:     core.Action{Kind: core.ActionDeletePath, Path: p, Permanent: true},
		})
	}
	return capItems(items, env.Cfg.MaxItems), nil
}

type trashScanner struct{}

func (trashScanner) Info() core.Info {
	return core.Info{ID: "trash", Name: "Trash", Description: "Files waiting in your Trash"}
}

func (trashScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	base := filepath.Join(env.Home, ".local", "share", "Trash")
	files := filepath.Join(base, "files")
	entries, err := os.ReadDir(files)
	if err != nil || len(entries) == 0 {
		return nil, nil
	}
	size, _ := core.DirSize(ctx, files)
	return []core.Item{{
		ID:         itemID("trash", base),
		Scanner:    "trash",
		Title:      "Trash",
		Path:       files,
		Size:       size,
		Risk:       core.RiskLow,
		Reversible: false,
		Explain:    explain.Must("trash", "size", core.FormatSize(size)),
		Detail:     []string{core.FormatSize(size) + " in " + itoa(len(entries)) + " items"},
		Action: core.Action{
			Kind:      core.ActionDeletePath,
			Path:      files,
			Paths:     []string{filepath.Join(base, "info")},
			Contents:  true,
			Permanent: true,
		},
	}}, nil
}
