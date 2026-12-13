package scanners

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

// ---------------------------------------------------------------- projects

type projectsScanner struct{}

func (projectsScanner) Info() core.Info {
	return core.Info{
		ID:          "projects",
		Name:        "Old node_modules",
		Description: "node_modules folders of projects you have not touched in a long time",
		Deep:        true,
	}
}

var projectMarkers = []string{"package.json", "package-lock.json", "yarn.lock", "pnpm-lock.yaml"}

func (projectsScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	err := walk(ctx, env, walkHooks{
		Skip: withoutSkip("node_modules"),
		Dir: func(p string, d fs.DirEntry) bool {
			if d.Name() != "node_modules" {
				return false
			}
			project := filepath.Dir(p)
			last := time.Time{}
			if fi, err := os.Stat(p); err == nil {
				last = fi.ModTime()
			}
			for _, m := range projectMarkers {
				if fi, err := os.Stat(filepath.Join(project, m)); err == nil && fi.ModTime().After(last) {
					last = fi.ModTime()
				}
			}
			age := env.Now().Sub(last)
			if age < env.Cfg.NodeModulesAge {
				return true
			}
			size, _ := core.DirSize(ctx, p)
			items = append(items, core.Item{
				ID:         itemID("projects", p),
				Scanner:    "projects",
				Title:      "node_modules in " + filepath.Base(project),
				Path:       p,
				Size:       size,
				Risk:       core.RiskLow,
				Reversible: true,
				Explain:    explain.Must("dev.project", "project", project, "age", core.FormatAge(age)),
				Action:     core.Action{Kind: core.ActionDeletePath, Path: p, Permanent: true},
			})
			return true
		},
	})
	return capItems(items, env.Cfg.MaxItems), err
}

// ------------------------------------------------------------------- large

type largeScanner struct{}

func (largeScanner) Info() core.Info {
	return core.Info{
		ID:          "large",
		Name:        "Large old files",
		Description: "Big files you have not modified in months (you decide what to keep)",
		Deep:        true,
	}
}

func (largeScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	err := walk(ctx, env, walkHooks{
		File: func(p string, fi fs.FileInfo) {
			if fi.Size() < env.Cfg.LargeSize {
				return
			}
			age := env.Now().Sub(fi.ModTime())
			if age < env.Cfg.LargeAge {
				return
			}
			items = append(items, core.Item{
				ID:         itemID("large", p),
				Scanner:    "large",
				Title:      filepath.Base(p),
				Path:       p,
				Size:       fi.Size(),
				Risk:       core.RiskHigh,
				Reversible: true,
				Explain: explain.Must("large.file", "name", filepath.Base(p),
					"size", core.FormatSize(fi.Size()), "age", core.FormatAge(age)),
				Detail: []string{p},
				Action: core.Action{Kind: core.ActionDeletePath, Path: p},
			})
		},
	})
	return capItems(items, env.Cfg.MaxItems), err
}

// -------------------------------------------------------------- duplicates

type duplicatesScanner struct{}

func (duplicatesScanner) Info() core.Info {
	return core.Info{
		ID:          "duplicates",
		Name:        "Duplicate files",
		Description: "Byte-for-byte identical files (one copy is always kept)",
		Deep:        true,
	}
}

type fileRec struct {
	path  string
	size  int64
	mtime time.Time
	dev   uint64
	ino   uint64
}

func hashFile(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var r io.Reader = f
	if limit > 0 {
		r = io.LimitReader(f, limit)
	}
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (duplicatesScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	bySize := map[int64][]fileRec{}
	err := walk(ctx, env, walkHooks{
		File: func(p string, fi fs.FileInfo) {
			if fi.Size() < env.Cfg.DupMinSize {
				return
			}
			dev, ino := core.FileID(fi)
			bySize[fi.Size()] = append(bySize[fi.Size()], fileRec{p, fi.Size(), fi.ModTime(), dev, ino})
		},
	})
	if err != nil {
		return nil, err
	}

	var items []core.Item
	for size, recs := range bySize {
		if err := ctx.Err(); err != nil {
			return items, err
		}
		recs = uniqueInodes(recs)
		if len(recs) < 2 {
			continue
		}
		for _, grp := range groupByHash(ctx, recs, 64<<10) {
			for _, full := range groupByHash(ctx, grp, 0) {
				if len(full) < 2 {
					continue
				}
				items = append(items, dupItem(size, full))
			}
		}
	}
	return capItems(items, env.Cfg.MaxItems), ctx.Err()
}

func uniqueInodes(recs []fileRec) []fileRec {
	type key struct{ dev, ino uint64 }
	seen := map[key]bool{}
	var out []fileRec
	for _, r := range recs {
		k := key{r.dev, r.ino}
		if r.ino != 0 && seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out
}

func groupByHash(ctx context.Context, recs []fileRec, limit int64) [][]fileRec {
	m := map[string][]fileRec{}
	for _, r := range recs {
		if ctx.Err() != nil {
			return nil
		}
		h, err := hashFile(r.path, limit)
		if err != nil {
			continue
		}
		m[h] = append(m[h], r)
	}
	var out [][]fileRec
	for _, g := range m {
		if len(g) >= 2 {
			out = append(out, g)
		}
	}
	return out
}

func dupItem(size int64, recs []fileRec) core.Item {
	sort.Slice(recs, func(i, j int) bool {
		if !recs[i].mtime.Equal(recs[j].mtime) {
			return recs[i].mtime.Before(recs[j].mtime)
		}
		return recs[i].path < recs[j].path
	})
	keep := recs[0]
	var remove []string
	detail := []string{"Keeps: " + keep.path}
	for _, r := range recs[1:] {
		remove = append(remove, r.path)
		detail = append(detail, "Removes: "+r.path)
	}
	name := filepath.Base(keep.path)
	return core.Item{
		ID:         itemID("duplicates", keep.path),
		Scanner:    "duplicates",
		Title:      fmt.Sprintf("%d copies of %s", len(recs), name),
		Path:       keep.path,
		Size:       size * int64(len(remove)),
		Risk:       core.RiskMedium,
		Reversible: true,
		Explain: explain.Must("dup.set", "count", itoa(len(recs)), "name", name,
			"size", core.FormatSize(size), "keep", keep.path),
		Detail: detail,
		Action: core.Action{Kind: core.ActionDeletePath, Path: remove[0], Paths: remove[1:]},
	}
}
