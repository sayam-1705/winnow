// Package scanners contains every Winnow scanner. A scanner only looks; it
// never modifies the system. Each one turns what it finds into core.Items
// that carry an explanation and the exact action that would remove them.
package scanners

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/sayam-1705/winnow/internal/core"
)

// All returns every scanner in display order.
func All() []core.Scanner {
	return []core.Scanner{
		tempScanner{},
		userCacheScanner{},
		trashScanner{},
		aptScanner{},
		kernelScanner{},
		snapScanner{},
		flatpakScanner{},
		dockerScanner{},
		logsScanner{},
		devCacheScanner{},
		projectsScanner{},
		largeScanner{},
		duplicatesScanner{},
		adminScanner{},
		aptPackagesScanner{},
		npmScanner{},
		pnpmScanner{},
		pipScanner{},
		debAppsScanner{},
		snapAppsScanner{},
		flatpakAppsScanner{},
		appCacheScanner{},
		leftoversScanner{},
	}
}

// itemID returns a stable identifier for an item.
func itemID(scanner, key string) string {
	h := sha256.Sum256([]byte(scanner + "|" + key))
	return scanner + ":" + hex.EncodeToString(h[:5])
}

// capItems sorts by size (largest first) and keeps at most max items.
func capItems(items []core.Item, max int) []core.Item {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Bytes() > items[j].Bytes() })
	if max > 0 && len(items) > max {
		return items[:max]
	}
	return items
}

// skipDirNames are never descended into by the user-content walkers: they
// are either protected, handled by another scanner, or pure noise.
var skipDirNames = map[string]bool{
	".git": true, "node_modules": true, ".cache": true, ".config": true,
	".ssh": true, ".gnupg": true, "snap": true, ".npm": true, ".cargo": true,
	".rustup": true, ".gradle": true, ".m2": true, ".docker": true,
}

func withoutSkip(names ...string) map[string]bool {
	m := map[string]bool{}
	for k, v := range skipDirNames {
		m[k] = v
	}
	for _, n := range names {
		delete(m, n)
	}
	return m
}

type walkHooks struct {
	Skip map[string]bool
	// Dir is called for each directory below a root; return true to skip it.
	Dir func(path string, d fs.DirEntry) bool
	// File is called for each regular file.
	File func(path string, fi fs.FileInfo)
}

// walk visits the configured scan roots without following symlinks or
// crossing onto other filesystems.
func walk(ctx context.Context, env *core.Env, h walkHooks) error {
	if h.Skip == nil {
		h.Skip = skipDirNames
	}
	trash := filepath.Join(env.Home, ".local", "share", "Trash")
	for _, root := range env.Roots() {
		rfi, err := os.Lstat(root)
		if err != nil || !rfi.IsDir() {
			continue
		}
		rdev, _ := core.FileID(rfi)
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if p == root {
					return nil
				}
				if h.Skip[d.Name()] && !(h.Dir != nil && d.Name() == "node_modules") || p == trash || env.Excluded(p) {
					return fs.SkipDir
				}
				if fi, ierr := d.Info(); ierr == nil {
					if dev, _ := core.FileID(fi); dev != rdev {
						return fs.SkipDir
					}
				}
				if h.Dir != nil && h.Dir(p, d) {
					return fs.SkipDir
				}
				return nil
			}
			if h.File == nil || !d.Type().IsRegular() {
				return nil
			}
			if fi, ierr := d.Info(); ierr == nil {
				h.File(p, fi)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
