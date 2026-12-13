package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
)

// ------------------------------------------------------------------ ignore

func (a *App) cmdIgnore(ctx context.Context, args []string) int {
	var list bool
	var remove string
	fs, _, eng, code := a.setup("ignore", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&list, "list", false, "show the items that are hidden")
		fs.StringVar(&remove, "remove", "", "comma-separated ids to show again")
	})
	if code >= 0 {
		return code
	}
	if eng.Ignore == nil {
		fmt.Fprintln(a.Err, "winnow: the ignore list is not available")
		return ExitFailure
	}
	switch {
	case list:
		entries := eng.Ignore.Entries()
		if len(entries) == 0 {
			fmt.Fprintln(a.Out, "No items are hidden.")
			return ExitOK
		}
		for _, e := range entries {
			fmt.Fprintf(a.Out, "%s  %s\n", e.ID, e.Title)
		}
		fmt.Fprintf(a.Out, "\n%d hidden. Show one again: winnow ignore --remove <id>\n", len(entries))
		return ExitOK
	case remove != "":
		rc := ExitOK
		for _, id := range splitList(remove) {
			ok, err := eng.Ignore.Remove(id)
			switch {
			case err != nil:
				fmt.Fprintln(a.Err, "winnow:", err)
				return ExitFailure
			case !ok:
				fmt.Fprintf(a.Err, "winnow: %s is not on the ignore list\n", id)
				rc = ExitFailure
			default:
				fmt.Fprintf(a.Out, "%s will be shown again.\n", id)
			}
		}
		return rc
	}

	var ids []string
	for _, arg := range fs.Args() {
		ids = append(ids, splitList(arg)...)
	}
	if len(ids) == 0 {
		fmt.Fprintln(a.Err, "usage: winnow ignore <id>[,<id>...]   (or --list, --remove <id>)")
		return ExitUsage
	}
	var scannerIDs []string
	seen := map[string]bool{}
	for _, id := range ids {
		if !core.ValidItemID(id) {
			fmt.Fprintf(a.Err, "winnow: %q is not an item id (ids look like apt:1a2b3c4d5e; see 'winnow scan')\n", id)
			return ExitUsage
		}
		if sc, _, _ := strings.Cut(id, ":"); !seen[sc] {
			seen[sc] = true
			scannerIDs = append(scannerIDs, sc)
		}
	}
	// Scan only to learn each item's title, so the list stays readable.
	// Anything already hidden is not returned by the scan, which is fine.
	results, err := eng.Scan(ctx, scannerIDs, true)
	if err != nil && len(results) == 0 {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	titles := map[string]string{}
	for _, r := range results {
		for _, it := range r.Items {
			titles[it.ID] = it.Title
		}
	}
	rc := ExitOK
	for _, id := range ids {
		title, found := titles[id]
		if !found && !eng.Ignore.Has(id) {
			fmt.Fprintf(a.Err, "winnow: item %s was not found; run 'winnow scan' to list current ids\n", id)
			rc = ExitFailure
			continue
		}
		if err := eng.Ignore.Add(id, title); err != nil {
			fmt.Fprintln(a.Err, "winnow:", err)
			return ExitFailure
		}
		fmt.Fprintf(a.Out, "Hidden: %s %s\n", id, title)
	}
	if rc == ExitOK {
		fmt.Fprintln(a.Out, "Show them again with: winnow ignore --remove <id>   (list: winnow ignore --list)")
	}
	return rc
}

// ------------------------------------------------------------------ config

func (a *App) cmdConfig(args []string) int {
	fs := flag.NewFlagSet("winnow config", flag.ContinueOnError)
	fs.SetOutput(a.Err)
	initFile := fs.Bool("init", false, "create the settings file with every option commented out")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if a.ConfigPath == "" {
		fmt.Fprintln(a.Err, "winnow: cannot find your home folder")
		return ExitFailure
	}
	if *initFile {
		if _, err := os.Stat(a.ConfigPath); err == nil {
			fmt.Fprintf(a.Out, "%s already exists; edit it to change settings.\n", a.ConfigPath)
			return ExitOK
		}
		if err := os.MkdirAll(filepath.Dir(a.ConfigPath), 0o755); err != nil {
			fmt.Fprintln(a.Err, "winnow:", err)
			return ExitFailure
		}
		if err := os.WriteFile(a.ConfigPath, []byte(core.ConfigTemplate), 0o644); err != nil {
			fmt.Fprintln(a.Err, "winnow:", err)
			return ExitFailure
		}
		fmt.Fprintf(a.Out, "Created %s\nRemove the # in front of a line to change that setting.\n", a.ConfigPath)
		return ExitOK
	}

	cfg := core.DefaultConfig()
	st, err := core.LoadFileSettings(a.ConfigPath, &cfg)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitUsage
	}
	state := "not created yet (winnow config --init creates it)"
	if _, err := os.Stat(a.ConfigPath); err == nil {
		state = "in use"
	}
	fmt.Fprintf(a.Out, "Settings file: %s (%s)\n\nEffective settings (command-line options override these):\n", a.ConfigPath, state)
	risk := st.MaxRisk
	if risk == "" {
		risk = "low"
	}
	journal := st.JournalKeep
	if journal == "" {
		journal = cfg.JournalKeep
	}
	fmt.Fprintf(a.Out, "  max_risk         = %s\n  tmp_age          = %s\n  large_size       = %s\n  large_age        = %s\n  dup_min_size     = %s\n  node_modules_age = %s\n  journal_keep     = %s\n  max_items        = %d\n  roots            = %s\n  exclude          = %s\n",
		risk, core.FormatAge(cfg.TmpAge), core.FormatSize(cfg.LargeSize), core.FormatAge(cfg.LargeAge),
		core.FormatSize(cfg.DupMinSize), core.FormatAge(cfg.NodeModulesAge), journal, cfg.MaxItems,
		listOrDefault(st.Roots, "(your home folder)"), listOrDefault(st.Exclude, "(none)"))
	return ExitOK
}

func listOrDefault(l []string, def string) string {
	if len(l) == 0 {
		return def
	}
	return strings.Join(l, ", ")
}
