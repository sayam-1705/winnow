// Package core holds Winnow's engine: the data model, the safety guard, the
// execution engine and the action log. It has no knowledge of specific
// scanners; those live in internal/scanners and plug in via the Scanner
// interface.
package core

import (
	"context"
	"fmt"
	"strings"
)

// Risk classifies how careful the user should be before removing an item.
type Risk int

const (
	// RiskLow items are regenerable or clearly disposable (caches, old logs).
	RiskLow Risk = iota
	// RiskMedium items are probably safe but have a visible side effect.
	RiskMedium
	// RiskHigh items may hold user data or are hard to undo.
	RiskHigh
)

func (r Risk) String() string {
	switch r {
	case RiskLow:
		return "low"
	case RiskMedium:
		return "medium"
	case RiskHigh:
		return "high"
	}
	return "unknown"
}

// ParseRisk converts "low", "medium" or "high" to a Risk.
func ParseRisk(s string) (Risk, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low":
		return RiskLow, nil
	case "medium", "med":
		return RiskMedium, nil
	case "high":
		return RiskHigh, nil
	}
	return RiskLow, fmt.Errorf("unknown risk %q (want low, medium or high)", s)
}

// MarshalText implements encoding.TextMarshaler so Risk is a string in JSON.
func (r Risk) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (r *Risk) UnmarshalText(b []byte) error {
	v, err := ParseRisk(string(b))
	if err != nil {
		return err
	}
	*r = v
	return nil
}

// ActionKind says how an item is removed.
type ActionKind string

const (
	// ActionDeletePath removes (or trashes) files via the safety Guard.
	ActionDeletePath ActionKind = "delete_path"
	// ActionPrivOp runs a named, allow-listed operation as root.
	ActionPrivOp ActionKind = "priv_op"
	// ActionCommand runs an unprivileged command (docker, flatpak).
	ActionCommand ActionKind = "command"
	// ActionReportOnly is shown to the user but never executed.
	ActionReportOnly ActionKind = "report_only"
)

// Names of privileged operations. The helper (internal/priv) validates the
// arguments of each one independently before running it.
const (
	OpAptAutoremove     = "apt-autoremove"
	OpAptClean          = "apt-clean"
	OpDpkgPurgeRC       = "dpkg-purge-rc"
	OpKernelRemove      = "kernel-remove"
	OpJournalVacuumSize = "journal-vacuum-size"
	OpSnapRemoveRev     = "snap-remove-rev"
	OpDeleteSystemPath  = "delete-system-path"
	OpAptRemove         = "apt-remove"
	// OpAptUninstall removes an application and the dependencies only it needed.
	OpAptUninstall = "apt-uninstall"
	// OpSnapRemoveApp removes a whole snap application.
	OpSnapRemoveApp = "snap-remove-app"
)

// IsBatchable reports whether several items using op can be merged into one
// privileged call by concatenating their arguments (one password prompt
// instead of many).
func IsBatchable(op string) bool {
	switch op {
	case OpDpkgPurgeRC, OpKernelRemove, OpDeleteSystemPath, OpAptRemove, OpAptUninstall:
		return true
	}
	return false
}

// Action describes exactly what Winnow will do for an item.
type Action struct {
	Kind ActionKind `json:"kind"`
	// Path (and Paths) are removed for ActionDeletePath.
	Path  string   `json:"path,omitempty"`
	Paths []string `json:"paths,omitempty"`
	// Contents removes the children of each path but keeps the directory.
	Contents bool `json:"contents,omitempty"`
	// Permanent deletes instead of moving to the Trash.
	Permanent bool `json:"permanent,omitempty"`
	// AppData lets the safety guard accept the curated leftover folders of
	// uninstalled applications in ~/.config (core.AppDataTable). Nothing
	// else in ~/.config is affected by it.
	AppData bool `json:"app_data,omitempty"`
	// Op and Args are used by ActionPrivOp.
	Op   string   `json:"op,omitempty"`
	Args []string `json:"args,omitempty"`
	// Cmd is the argv used by ActionCommand.
	Cmd []string `json:"cmd,omitempty"`
}

// DescribeAction returns a one-line, human readable version of an Action.
func DescribeAction(a Action) string {
	switch a.Kind {
	case ActionDeletePath:
		verb := "move to Trash"
		if a.Permanent {
			verb = "delete permanently"
		}
		var paths []string
		if a.Path != "" {
			paths = append(paths, a.Path)
		}
		paths = append(paths, a.Paths...)
		what := strings.Join(truncateArgs(paths, 4), ", ")
		if a.Contents {
			what = "contents of " + what
		}
		return verb + ": " + what
	case ActionPrivOp:
		s := "as root: " + a.Op
		if len(a.Args) > 0 {
			s += " " + strings.Join(truncateArgs(a.Args, 6), " ")
		}
		return s
	case ActionCommand:
		return "run: " + strings.Join(a.Cmd, " ")
	case ActionReportOnly:
		return "report only (Winnow will not change this)"
	}
	return string(a.Kind)
}

func truncateArgs(args []string, n int) []string {
	if len(args) <= n {
		return args
	}
	out := append([]string{}, args[:n]...)
	return append(out, fmt.Sprintf("... (+%d more)", len(args)-n))
}

// Explanation answers "what is this and is it safe to remove?" for one item.
type Explanation struct {
	What      string `json:"what"`
	Why       string `json:"why"`
	IfRemoved string `json:"if_removed"`
	Undo      string `json:"undo"`
}

// SizeUnknown is used when an item's size cannot be determined cheaply.
const SizeUnknown int64 = -1

// Item is one thing Winnow can clean up.
type Item struct {
	ID         string      `json:"id"`
	Scanner    string      `json:"scanner"`
	Title      string      `json:"title"`
	Path       string      `json:"path,omitempty"`
	Size       int64       `json:"size"`
	Risk       Risk        `json:"risk"`
	Reversible bool        `json:"reversible"`
	Explain    Explanation `json:"explain"`
	Action     Action      `json:"action"`
	Detail     []string    `json:"detail,omitempty"`
}

// ReportOnly reports whether the item can only be viewed, never cleaned.
func (i Item) ReportOnly() bool { return i.Action.Kind == ActionReportOnly }

// DefaultSelected reports whether the item is pre-selected in plans.
func (i Item) DefaultSelected() bool { return i.Risk == RiskLow && !i.ReportOnly() }

// Bytes returns the size, treating unknown sizes as zero.
func (i Item) Bytes() int64 {
	if i.Size < 0 {
		return 0
	}
	return i.Size
}

// Info describes a scanner for listings and the GUI.
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Deep scanners are slow (walk whole directory trees) and only run when
	// asked for explicitly.
	Deep bool `json:"deep"`
	// Inventory scanners list things you installed on purpose (packages).
	// They never run unless named, their items are never selected by
	// default, and `winnow clean` only removes them when you pick them.
	Inventory bool `json:"inventory"`
}

// Scanner finds cleanup candidates in one area of the system. Scanners must
// not modify anything; they only report Items.
type Scanner interface {
	Info() Info
	Scan(ctx context.Context, env *Env) ([]Item, error)
}

// ScanResult is the outcome of running one scanner.
type ScanResult struct {
	Scanner Info   `json:"scanner"`
	Items   []Item `json:"items"`
	Error   string `json:"error,omitempty"`
	// Ignored counts items hidden because they are on the user's ignore list.
	Ignored int `json:"ignored,omitempty"`
}

// TotalBytes sums the known sizes of items.
func TotalBytes(items []Item) int64 {
	var n int64
	for _, it := range items {
		n += it.Bytes()
	}
	return n
}
