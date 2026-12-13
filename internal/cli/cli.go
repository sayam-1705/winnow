// Package cli implements the winnow command line: scan, clean, explain,
// list, log and gui.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
)

// App wires the command line to an engine. Everything environment-specific
// is injected so the commands can be tested.
type App struct {
	Out, Err io.Writer
	In       io.Reader
	Version  string
	LogPath  string
	// ConfigPath is the settings file (empty disables it); its values become
	// the defaults of the command-line options.
	ConfigPath string
	settings   core.FileSettings
	NewEngine  func(cfg core.Config) (*core.Engine, error)
	IsTTY      func() bool
	ServeGUI   func(ctx context.Context, eng *core.Engine, addr string, open bool, out io.Writer) error
}

// Exit codes.
const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
)

const usageText = `Winnow - know what you're removing.
A safe, explainable cleanup tool for Ubuntu.

Usage:
  winnow <command> [options]

Commands:
  scan      Find things that can be cleaned up (never changes anything)
  clean     Preview, confirm and remove items
  explain   Explain one item: what it is, why it exists, what happens if removed
  packages  List installed packages (apt, npm, pnpm, pip) so you can remove them
  apps      List installed applications (.deb, snap, Flatpak) so you can uninstall them
  ignore    Hide items you want to keep (--list, --remove to undo)
  config    Show or create the settings file (config --init)
  list      List the available scanners
  log       Show what Winnow has removed before; 'log --reinstall' prints the commands to put it back
  gui       Open the graphical interface in your browser
  completion  Print a shell completion script (bash, zsh or fish)
  version   Print the version

Common options (scan, clean, explain, gui):
  --only a,b            run only these scanners (see 'winnow list')
  --deep                also run the slow scanners (large files, duplicates, node_modules)
  --root dir[,dir]      folders for the deep scanners (default: your home folder)
  --exclude dir[,dir]   folders to skip
  --tmp-age 7d          age after which /tmp entries are listed
  --large-size 500M     minimum size for "large old files"
  --large-age 90d       minimum age for "large old files"
  --dup-min-size 1M     minimum size for the duplicate finder
  --node-modules-age 90d  idle time before node_modules is listed
  --journal-keep 200M   journal size to keep

clean options:
  --max-risk low|medium|high   highest risk to select by default (default low)
  --select id,id               clean exactly these items (from 'winnow scan' or 'winnow packages')
  --all-in scanner[,scanner]   select every item of these scanners (e.g. pkg-npm)
  --dry-run                    show what would happen, change nothing
  --yes                        do not ask for confirmation
  --permanent                  delete files instead of moving them to the Trash

Examples:
  winnow scan
  winnow scan --deep --root ~/projects
  winnow explain apt:1a2b3c4d5e
  winnow clean --dry-run
  winnow clean --max-risk medium
  winnow packages --only npm,pip --filter eslint
  winnow apps --filter docker
  winnow clean --select app-deb:0a1b2c3d4e --dry-run
  winnow clean --select pkg-npm:0a1b2c3d4e --dry-run
  winnow clean --all-in pkg-pip --dry-run
`

// Run executes one command and returns the process exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.Err, usageText)
		return ExitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "scan":
		return a.cmdScan(ctx, rest)
	case "clean":
		return a.cmdClean(ctx, rest)
	case "explain":
		return a.cmdExplain(ctx, rest)
	case "apps":
		return a.cmdApps(ctx, rest)
	case "packages":
		return a.cmdPackages(ctx, rest)
	case "list":
		return a.cmdList(rest)
	case "log":
		return a.cmdLog(rest)
	case "completion":
		return a.cmdCompletion(rest)
	case "ignore":
		return a.cmdIgnore(ctx, rest)
	case "config":
		return a.cmdConfig(rest)
	case "gui":
		return a.cmdGUI(ctx, rest)
	case "version", "--version", "-v":
		fmt.Fprintf(a.Out, "winnow %s\n", a.Version)
		return ExitOK
	case "help", "-h", "--help":
		fmt.Fprint(a.Out, usageText)
		return ExitOK
	}
	fmt.Fprintf(a.Err, "winnow: unknown command %q\n\n%s", cmd, usageText)
	return ExitUsage
}

// ----------------------------------------------------------------- options

type durValue struct{ p *time.Duration }

func (d durValue) String() string {
	if d.p == nil {
		return ""
	}
	return core.FormatAge(*d.p)
}
func (d durValue) Set(s string) error {
	v, err := core.ParseDuration(s)
	if err != nil {
		return err
	}
	*d.p = v
	return nil
}

type sizeValue struct{ p *int64 }

func (s sizeValue) String() string {
	if s.p == nil {
		return ""
	}
	return core.FormatSize(*s.p)
}
func (s sizeValue) Set(v string) error {
	n, err := core.ParseSize(v)
	if err != nil {
		return err
	}
	*s.p = n
	return nil
}

type options struct {
	cfg         core.Config
	root        string
	exclude     string
	journalKeep string
	only        string
	deep        bool
	fileErr     error
}

var journalKeepRe = regexp.MustCompile(`^[0-9]{1,6}[KMG]$`)

func (a *App) flags(name string) (*flag.FlagSet, *options) {
	o := &options{cfg: core.DefaultConfig(), journalKeep: "200M"}
	if a.ConfigPath != "" {
		st, err := core.LoadFileSettings(a.ConfigPath, &o.cfg)
		if err != nil {
			o.fileErr = err
		} else {
			a.settings = st
			if st.JournalKeep != "" {
				o.journalKeep = st.JournalKeep
			}
			o.root = strings.Join(st.Roots, ",")
			o.exclude = strings.Join(st.Exclude, ",")
		}
	}
	fs := flag.NewFlagSet("winnow "+name, flag.ContinueOnError)
	fs.SetOutput(a.Err)
	fs.Var(durValue{&o.cfg.TmpAge}, "tmp-age", "age after which /tmp entries are listed")
	fs.Var(sizeValue{&o.cfg.LargeSize}, "large-size", "minimum size for large old files")
	fs.Var(durValue{&o.cfg.LargeAge}, "large-age", "minimum age for large old files")
	fs.Var(sizeValue{&o.cfg.DupMinSize}, "dup-min-size", "minimum size for the duplicate finder")
	fs.Var(durValue{&o.cfg.NodeModulesAge}, "node-modules-age", "idle time before node_modules is listed")
	fs.StringVar(&o.journalKeep, "journal-keep", o.journalKeep, "journal size to keep")
	fs.StringVar(&o.root, "root", o.root, "comma-separated folders for the deep scanners")
	fs.StringVar(&o.exclude, "exclude", o.exclude, "comma-separated folders to skip")
	fs.StringVar(&o.only, "only", "", "comma-separated scanner ids")
	fs.BoolVar(&o.deep, "deep", false, "also run the slow scanners")
	return fs, o
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func absDir(p string, mustExist bool) (string, error) {
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	} else if mustExist {
		return "", fmt.Errorf("folder %s does not exist", p)
	}
	return abs, nil
}

func (o *options) finish() (core.Config, error) {
	cfg := o.cfg
	if !journalKeepRe.MatchString(o.journalKeep) {
		return cfg, fmt.Errorf("--journal-keep must look like 200M, got %q", o.journalKeep)
	}
	n, err := core.ParseSize(o.journalKeep)
	if err != nil {
		return cfg, err
	}
	cfg.JournalKeep, cfg.JournalKeepBytes = o.journalKeep, n
	for _, r := range splitList(o.root) {
		abs, err := absDir(r, true)
		if err != nil {
			return cfg, err
		}
		cfg.ScanRoots = append(cfg.ScanRoots, abs)
	}
	for _, x := range splitList(o.exclude) {
		abs, err := absDir(x, false)
		if err != nil {
			return cfg, err
		}
		cfg.Exclude = append(cfg.Exclude, abs)
	}
	return cfg, nil
}

// setup parses flags and builds the engine. A non-zero code means the caller
// should return it immediately.
func (a *App) setup(name string, args []string, extra func(*flag.FlagSet)) (*flag.FlagSet, *options, *core.Engine, int) {
	fs, o := a.flags(name)
	if o.fileErr != nil {
		fmt.Fprintln(a.Err, "winnow:", o.fileErr)
		fmt.Fprintln(a.Err, "      Fix the line above, or run 'winnow config' to see the settings in use.")
		return nil, nil, nil, ExitUsage
	}
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, nil, nil, ExitOK
		}
		return nil, nil, nil, ExitUsage
	}
	cfg, err := o.finish()
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return nil, nil, nil, ExitUsage
	}
	eng, err := a.NewEngine(cfg)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return nil, nil, nil, ExitFailure
	}
	if eng.Env.UID == 0 && eng.Env.Root == "/" {
		fmt.Fprintln(a.Err, "note: running as root, so Winnow inspects root's home folder, not yours.\n"+
			"      Run it as your normal user; it asks for the administrator password only when needed.")
	}
	return fs, o, eng, -1
}

// -------------------------------------------------------------------- list

func (a *App) cmdList(args []string) int {
	eng, err := a.NewEngine(core.DefaultConfig())
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tMODE\tDESCRIPTION")
	for _, s := range eng.Scanners {
		i := s.Info()
		mode := "quick"
		if i.Deep {
			mode = "deep"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", i.ID, mode, i.Description)
	}
	tw.Flush()
	fmt.Fprintln(a.Out, "\nDeep scanners only run with --deep or when named with --only.")
	return ExitOK
}

// -------------------------------------------------------------------- scan

type itemView struct {
	core.Item
	ActionText string `json:"action_text"`
}

type resultView struct {
	Scanner    core.Info  `json:"scanner"`
	Items      []itemView `json:"items"`
	Error      string     `json:"error,omitempty"`
	TotalBytes int64      `json:"total_bytes"`
}

func toViews(results []core.ScanResult) []resultView {
	out := make([]resultView, len(results))
	for i, r := range results {
		v := resultView{Scanner: r.Scanner, Error: r.Error, TotalBytes: core.TotalBytes(r.Items), Items: []itemView{}}
		for _, it := range r.Items {
			v.Items = append(v.Items, itemView{Item: it, ActionText: core.DescribeAction(it.Action)})
		}
		out[i] = v
	}
	return out
}

func (a *App) cmdScan(ctx context.Context, args []string) int {
	var asJSON, explainAll bool
	fs, o, eng, code := a.setup("scan", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&asJSON, "json", false, "print machine-readable JSON")
		fs.BoolVar(&explainAll, "explain", false, "print the explanation of every item")
	})
	if code >= 0 {
		return code
	}
	_ = fs
	results, err := eng.Scan(ctx, splitList(o.only), o.deep)
	if err != nil && len(results) == 0 {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	if asJSON {
		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(toViews(results)); err != nil {
			fmt.Fprintln(a.Err, "winnow:", err)
			return ExitFailure
		}
		return ExitOK
	}
	a.printResults(results, explainAll)
	return ExitOK
}

func riskLabel(it core.Item) string {
	if it.ReportOnly() {
		return "report"
	}
	return it.Risk.String()
}

func (a *App) printResults(results []core.ScanResult, explainAll bool) {
	var total, selected int64
	var count int
	for _, r := range results {
		fmt.Fprintf(a.Out, "\n== %s (%s)", r.Scanner.Name, r.Scanner.ID)
		if len(r.Items) > 0 {
			fmt.Fprintf(a.Out, " - %d items, %s", len(r.Items), core.FormatSize(core.TotalBytes(r.Items)))
		}
		fmt.Fprintln(a.Out)
		if r.Error != "" {
			fmt.Fprintf(a.Out, "  ! %s\n", r.Error)
		}
		if len(r.Items) == 0 && r.Error == "" {
			fmt.Fprintln(a.Out, "  nothing to clean")
			continue
		}
		tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
		for _, it := range r.Items {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", it.ID, core.FormatSize(it.Size), riskLabel(it), it.Title)
			count++
			if !it.ReportOnly() {
				total += it.Bytes()
			}
			if it.DefaultSelected() {
				selected += it.Bytes()
			}
		}
		tw.Flush()
		if explainAll {
			for _, it := range r.Items {
				fmt.Fprintf(a.Out, "\n  --- %s\n", it.Title)
				printExplanation(a.Out, it, "  ")
			}
		}
	}
	fmt.Fprintf(a.Out, "\n%d items found, %s reclaimable in total, %s at low risk.\n",
		count, core.FormatSize(total), core.FormatSize(selected))
	hidden := 0
	for _, r := range results {
		hidden += r.Ignored
	}
	if hidden > 0 {
		fmt.Fprintf(a.Out, "%d items are hidden by your ignore list (winnow ignore --list).\n", hidden)
	}
	fmt.Fprintln(a.Out, "Next: 'winnow explain <id>' for details, 'winnow clean --dry-run' to preview.")
}

func printExplanation(w io.Writer, it core.Item, indent string) {
	row := func(label, text string) {
		if text != "" {
			fmt.Fprintf(w, "%s%-14s %s\n", indent, label, text)
		}
	}
	row("What it is:", it.Explain.What)
	row("Why it exists:", it.Explain.Why)
	row("If removed:", it.Explain.IfRemoved)
	row("How to undo:", it.Explain.Undo)
	row("Risk:", it.Risk.String())
	row("Winnow will:", core.DescribeAction(it.Action))
	if it.Path != "" {
		row("Path:", it.Path)
	}
	for i, d := range it.Detail {
		if i == 0 {
			row("Details:", d)
		} else {
			fmt.Fprintf(w, "%s%-14s %s\n", indent, "", d)
		}
	}
}

// ----------------------------------------------------------------- explain

func (a *App) cmdExplain(ctx context.Context, args []string) int {
	fs, _, eng, code := a.setup("explain", args, nil)
	if code >= 0 {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(a.Err, "usage: winnow explain <item-id>   (ids come from 'winnow scan')")
		return ExitUsage
	}
	id := fs.Arg(0)
	scannerID, _, ok := strings.Cut(id, ":")
	if !ok {
		fmt.Fprintf(a.Err, "winnow: %q is not an item id (expected something like apt:1a2b3c4d5e)\n", id)
		return ExitUsage
	}
	results, err := eng.Scan(ctx, []string{scannerID}, true)
	if err != nil && len(results) == 0 {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	var match []core.Item
	for _, r := range results {
		for _, it := range r.Items {
			if it.ID == id || strings.HasPrefix(it.ID, id) {
				match = append(match, it)
			}
		}
	}
	switch len(match) {
	case 0:
		fmt.Fprintf(a.Err, "winnow: no item %q found (it may already be gone; run 'winnow scan' again)\n", id)
		return ExitFailure
	case 1:
		it := match[0]
		fmt.Fprintf(a.Out, "%s  (%s, %s)\n\n", it.Title, it.ID, core.FormatSize(it.Size))
		printExplanation(a.Out, it, "")
		return ExitOK
	}
	fmt.Fprintf(a.Err, "winnow: %q matches %d items; use a longer id\n", id, len(match))
	return ExitUsage
}

// ------------------------------------------------------------------- clean

func (a *App) cmdClean(ctx context.Context, args []string) int {
	var maxRiskStr, selectStr, allInStr string
	var yes, dryRun, permanent bool
	_, o, eng, code := a.setup("clean", args, func(fs *flag.FlagSet) {
		defaultRisk := a.settings.MaxRisk
		if defaultRisk == "" {
			defaultRisk = "low"
		}
		fs.StringVar(&maxRiskStr, "max-risk", defaultRisk, "highest risk selected by default")
		fs.StringVar(&selectStr, "select", "", "comma-separated item ids")
		fs.StringVar(&allInStr, "all-in", "", "comma-separated scanner ids: select every item of these scanners")
		fs.BoolVar(&yes, "yes", false, "do not ask for confirmation")
		fs.BoolVar(&dryRun, "dry-run", false, "show what would happen, change nothing")
		fs.BoolVar(&permanent, "permanent", false, "delete files instead of moving them to the Trash")
	})
	if code >= 0 {
		return code
	}
	maxRisk, err := core.ParseRisk(maxRiskStr)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitUsage
	}
	only := splitList(o.only)
	ids := splitList(selectStr)
	allIn, err := scannerIDs(eng, splitList(allInStr), "")
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitUsage
	}
	explicit := len(ids) > 0 || len(allIn) > 0
	if explicit {
		// scan the scanners the chosen ids and --all-in belong to
		seen := map[string]bool{}
		for _, sc := range only {
			seen[sc] = true
		}
		addScanner := func(sc string) {
			if !seen[sc] {
				seen[sc] = true
				only = append(only, sc)
			}
		}
		if len(only) == 0 || len(allIn) > 0 {
			for _, id := range ids {
				if sc, _, ok := strings.Cut(id, ":"); ok {
					addScanner(sc)
				}
			}
			for _, sc := range allIn {
				addScanner(sc)
			}
		}
	}
	results, err := eng.Scan(ctx, only, o.deep || explicit)
	if err != nil && len(results) == 0 {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	for _, r := range results {
		if r.Error != "" {
			fmt.Fprintf(a.Err, "warning: %s: %s\n", r.Scanner.ID, r.Error)
		}
	}

	var items []core.Item
	seenItem := map[string]bool{}
	add := func(it core.Item) {
		if !seenItem[it.ID] {
			seenItem[it.ID] = true
			items = append(items, it)
		}
	}
	if explicit {
		byID := map[string]core.Item{}
		for _, r := range results {
			for _, it := range r.Items {
				byID[it.ID] = it
			}
		}
		for _, id := range ids {
			it, ok := byID[id]
			if !ok {
				fmt.Fprintf(a.Err, "winnow: item %q was not found; run 'winnow scan', 'winnow packages' or 'winnow apps' to list current ids\n", id)
				return ExitFailure
			}
			add(it)
		}
		inAll := map[string]bool{}
		for _, sc := range allIn {
			inAll[sc] = true
		}
		for _, r := range results {
			if !inAll[r.Scanner.ID] {
				continue
			}
			for _, it := range r.Items {
				if !it.ReportOnly() {
					add(it)
				}
			}
		}
	} else {
		skippedInventory := false
		for _, r := range results {
			if r.Scanner.Inventory {
				// Package lists are things you installed on purpose; they are
				// only removed when picked with --select or --all-in.
				skippedInventory = skippedInventory || len(r.Items) > 0
				continue
			}
			for _, it := range r.Items {
				if !it.ReportOnly() && it.Risk <= maxRisk {
					add(it)
				}
			}
		}
		if skippedInventory {
			fmt.Fprintln(a.Err, "note: package and app lists are never cleaned in bulk by default; pick items with --select or use --all-in <scanner>")
		}
	}
	if len(items) == 0 {
		fmt.Fprintln(a.Out, "Nothing to clean.")
		return ExitOK
	}

	// Validate everything first. Anything the safety rules refuse is dropped
	// from the plan with an explanation.
	check := eng.Execute(ctx, items, core.ExecOptions{DryRun: true, Permanent: permanent})
	var plan []core.Item
	var planned []core.Outcome
	for i, c := range check {
		if c.Status == core.StatusFailed || c.Status == core.StatusSkipped {
			fmt.Fprintf(a.Err, "skipping %s: %s\n", items[i].Title, c.Message)
			continue
		}
		plan = append(plan, items[i])
		planned = append(planned, c)
	}
	if len(plan) == 0 {
		fmt.Fprintln(a.Out, "Nothing can be cleaned safely.")
		return ExitFailure
	}
	a.printPlan(plan, permanent)
	a.printSideEffects(plan, planned)
	if dryRun {
		fmt.Fprintln(a.Out, "\nDry run: nothing was changed.")
		return ExitOK
	}

	if !yes {
		if a.IsTTY == nil || !a.IsTTY() {
			fmt.Fprintln(a.Err, "winnow: refusing to delete without confirmation; run in a terminal or pass --yes")
			return ExitUsage
		}
		if !a.confirm(fmt.Sprintf("\nRemove these %d items?", len(plan))) {
			fmt.Fprintln(a.Out, "Cancelled. Nothing was changed.")
			return ExitOK
		}
	}

	outcomes := eng.Execute(ctx, plan, core.ExecOptions{Permanent: permanent})
	rc := a.printOutcomes(outcomes)
	a.printRestoreHint(plan, outcomes)
	return rc
}

// printRestoreHint shows the commands that put back what was just removed.
func (a *App) printRestoreHint(plan []core.Item, outcomes []core.Outcome) {
	var entries []core.LogEntry
	for i, o := range outcomes {
		entries = append(entries, core.LogEntry{Action: plan[i].Action, Status: o.Status, AlsoRemoved: o.AlsoRemoved})
	}
	cmds := core.ReinstallPlan(entries, time.Time{})
	if len(cmds) == 0 {
		return
	}
	fmt.Fprintln(a.Out, "\nTo put back what you removed, run:")
	for _, c := range cmds {
		fmt.Fprintln(a.Out, "  "+c)
	}
	fmt.Fprintln(a.Out, "(This list is kept: winnow log --reinstall)")
}

// printSideEffects shows what else a removal would take with it (the other
// packages apt would remove), so nobody confirms a cascade without seeing it.
func (a *App) printSideEffects(plan []core.Item, planned []core.Outcome) {
	const marker = core.AlsoRemovedMarker
	shown := false
	for i, o := range planned {
		_, note, ok := strings.Cut(o.Message, marker)
		if !ok {
			continue
		}
		if !shown {
			fmt.Fprintln(a.Out, "\nWarning: removing these also removes other packages that depend on them:")
			shown = true
		}
		fmt.Fprintf(a.Out, "  %s: %s%s\n", plan[i].Title, marker, note)
	}
}

func (a *App) printPlan(plan []core.Item, permanent bool) {
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "\nID\tSIZE\tRISK\tITEM\tACTION")
	var total int64
	privSteps := 0
	for _, it := range plan {
		a := it.Action
		a.Permanent = a.Permanent || permanent
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", it.ID, core.FormatSize(it.Size), it.Risk, it.Title, core.DescribeAction(a))
		total += it.Bytes()
		if it.Action.Kind == core.ActionPrivOp {
			privSteps++
		}
	}
	tw.Flush()
	fmt.Fprintf(a.Out, "\n%d items, about %s.\n", len(plan), core.FormatSize(total))
	if privSteps > 0 {
		fmt.Fprintf(a.Out, "%d steps need administrator rights; you will be asked for your password.\n", privSteps)
	}
}

func (a *App) printOutcomes(outcomes []core.Outcome) int {
	var freed, trashed int64
	failed := 0
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	for _, o := range outcomes {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", strings.ToUpper(string(o.Status)), o.Title, o.Message)
		freed += o.Freed
		trashed += o.Trashed
		if o.Status == core.StatusFailed {
			failed++
		}
	}
	tw.Flush()
	fmt.Fprintf(a.Out, "\nFreed %s", core.FormatSize(freed))
	if trashed > 0 {
		fmt.Fprintf(a.Out, ", moved %s to the Trash (empty it to free the space)", core.FormatSize(trashed))
	}
	fmt.Fprintln(a.Out, ".")
	if failed > 0 {
		fmt.Fprintf(a.Out, "%d items failed.\n", failed)
		return ExitFailure
	}
	return ExitOK
}

func (a *App) confirm(prompt string) bool {
	fmt.Fprint(a.Out, prompt+" [y/N] ")
	line, _ := bufio.NewReader(a.In).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// --------------------------------------------------------------------- log

func (a *App) cmdLog(args []string) int {
	fs := flag.NewFlagSet("winnow log", flag.ContinueOnError)
	fs.SetOutput(a.Err)
	n := fs.Int("n", 20, "number of entries to show (0 = all)")
	reinstall := fs.Bool("reinstall", false, "print the commands that reinstall what Winnow removed")
	since := fs.String("since", "", "with --reinstall: only removals newer than this age (7d, 12w, 1y)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *reinstall {
		return a.logReinstall(*since)
	}
	entries, err := core.ReadLog(a.LogPath, *n)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	if len(entries) == 0 {
		fmt.Fprintln(a.Out, "No actions recorded yet.")
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	for _, e := range entries {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Time.Format("2006-01-02 15:04"), strings.ToUpper(string(e.Status)),
			core.FormatSize(e.Freed+e.Trashed), e.Title)
	}
	tw.Flush()
	return ExitOK
}

// logReinstall prints the commands that restore everything Winnow removed
// (successful removals only), newest state of the log, optionally limited by age.
func (a *App) logReinstall(since string) int {
	var from time.Time
	if since != "" {
		d, err := core.ParseDuration(since)
		if err != nil {
			fmt.Fprintln(a.Err, "winnow:", err)
			return ExitUsage
		}
		from = time.Now().Add(-d)
	}
	entries, err := core.ReadLog(a.LogPath, 0)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	cmds := core.ReinstallPlan(entries, from)
	if len(cmds) == 0 {
		fmt.Fprintln(a.Out, "Nothing to reinstall: Winnow has not removed any packages or applications"+
			map[bool]string{true: " in that period", false: ""}[since != ""]+".")
		return ExitOK
	}
	fmt.Fprintln(a.Out, "# Commands that put back what Winnow removed. Review them, then run the ones you want.")
	for _, c := range cmds {
		fmt.Fprintln(a.Out, c)
	}
	return ExitOK
}

// --------------------------------------------------------------------- gui

func (a *App) cmdGUI(ctx context.Context, args []string) int {
	var addr string
	var noOpen bool
	_, _, eng, code := a.setup("gui", args, func(fs *flag.FlagSet) {
		fs.StringVar(&addr, "addr", "127.0.0.1:0", "address to listen on (loopback only)")
		fs.BoolVar(&noOpen, "no-open", false, "do not open the browser automatically")
	})
	if code >= 0 {
		return code
	}
	if a.ServeGUI == nil {
		fmt.Fprintln(a.Err, "winnow: the GUI is not available in this build")
		return ExitFailure
	}
	if err := a.ServeGUI(ctx, eng, addr, !noOpen, a.Out); err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	return ExitOK
}
