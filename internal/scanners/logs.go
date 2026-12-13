package scanners

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

type logsScanner struct{}

func (logsScanner) Info() core.Info {
	return core.Info{
		ID:          "logs",
		Name:        "Logs and crash reports",
		Description: "systemd journal, rotated logs in /var/log, crash reports and core dumps",
	}
}

var journalRe = regexp.MustCompile(`take up ([0-9.]+[KMGT]?)\b`)

const maxPrivPaths = 400

type fileEntry struct {
	path string
	size int64
}

func tooManyDetail(entries []fileEntry) []string {
	var d []string
	for i, e := range entries {
		if i == 8 {
			d = append(d, fmt.Sprintf("... and %d more", len(entries)-8))
			break
		}
		d = append(d, fmt.Sprintf("%s (%s)", e.path, core.FormatSize(e.size)))
	}
	return d
}

func (logsScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	var errs []error

	if env.Run.Has("journalctl") {
		out, err := env.Run.Run(ctx, "journalctl", "--disk-usage")
		if err != nil {
			errs = append(errs, fmt.Errorf("journalctl: %w", err))
		} else if m := journalRe.FindStringSubmatch(string(out)); m != nil {
			if used, err := core.ParseSize(m[1]); err == nil {
				keep := env.Cfg.JournalKeepBytes
				if used > keep+(10<<20) {
					items = append(items, core.Item{
						ID:         itemID("logs", "journal"),
						Scanner:    "logs",
						Title:      "systemd journal (keep " + env.Cfg.JournalKeep + ")",
						Size:       used - keep,
						Risk:       core.RiskLow,
						Reversible: false,
						Explain:    explain.Must("logs.journal", "size", core.FormatSize(used), "keep", env.Cfg.JournalKeep),
						Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpJournalVacuumSize, Args: []string{env.Cfg.JournalKeep}},
					})
				}
			}
		}
	}

	var rotated []fileEntry
	logRoot := env.Path("/var/log")
	_ = filepath.WalkDir(logRoot, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if d.Name() == "journal" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && core.RotatedLogRe.MatchString(d.Name()) {
			if fi, err := d.Info(); err == nil {
				rotated = append(rotated, fileEntry{p, fi.Size()})
			}
		}
		return nil
	})
	if len(rotated) > 0 {
		items = append(items, bundleItem("rotated", "Rotated log files", "logs.rotated", logRoot, rotated))
	}

	var crashes []fileEntry
	for _, dir := range []string{"/var/crash", "/var/lib/systemd/coredump"} {
		entries, err := os.ReadDir(env.Path(dir))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Name() == ".gitkeep" {
				continue
			}
			p := filepath.Join(env.Path(dir), e.Name())
			if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
				crashes = append(crashes, fileEntry{p, fi.Size()})
			}
		}
	}
	if len(crashes) > 0 {
		items = append(items, bundleItem("crash", "Crash reports and core dumps", "logs.crash", env.Path("/var/crash"), crashes))
	}

	var err error
	if len(errs) > 0 {
		err = errsJoin(errs)
	}
	return items, err
}

// bundleItem packs many system files into one item removed by the
// delete-system-path privileged operation.
func bundleItem(key, title, rule, dir string, files []fileEntry) core.Item {
	sort.Slice(files, func(i, j int) bool { return files[i].size > files[j].size })
	if len(files) > maxPrivPaths {
		files = files[:maxPrivPaths]
	}
	var total int64
	args := make([]string, 0, len(files))
	for _, f := range files {
		total += f.size
		args = append(args, f.path)
	}
	return core.Item{
		ID:         itemID("logs", key),
		Scanner:    "logs",
		Title:      fmt.Sprintf("%s (%d files)", title, len(files)),
		Path:       dir,
		Size:       total,
		Risk:       core.RiskLow,
		Reversible: false,
		Explain:    explain.Must(rule, "count", itoa(len(files))),
		Detail:     tooManyDetail(files),
		Action:     core.Action{Kind: core.ActionPrivOp, Op: core.OpDeleteSystemPath, Args: args},
	}
}
