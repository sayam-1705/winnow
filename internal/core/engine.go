package core

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// PrivRunner performs allow-listed operations as root.
type PrivRunner interface {
	Do(ctx context.Context, op string, args []string) error
}

// PrivChecker is optionally implemented by a PrivRunner so dry runs can
// validate an operation without executing it.
type PrivChecker interface {
	Check(ctx context.Context, op string, args []string) error
}

// PrivPreviewer is optionally implemented by a PrivRunner. Preview validates
// an operation like Check and also returns a short note about side effects,
// for example the other packages that removing a package would take with it.
type PrivPreviewer interface {
	Preview(ctx context.Context, op string, args []string) (note string, err error)
}

// Status is the result of executing one item.
type Status string

// Execution statuses.
const (
	StatusOK      Status = "ok"
	StatusDryRun  Status = "dry-run"
	StatusSkipped Status = "skipped"
	StatusFailed  Status = "failed"
)

// Outcome reports what happened to one item.
type Outcome struct {
	ItemID  string `json:"item_id"`
	Title   string `json:"title"`
	Status  Status `json:"status"`
	Freed   int64  `json:"freed"`
	Trashed int64  `json:"trashed"`
	Message string `json:"message,omitempty"`
	// AlsoRemoved lists other packages that were removed together with this one.
	AlsoRemoved []string `json:"also_removed,omitempty"`
}

// ExecOptions controls Execute.
type ExecOptions struct {
	// DryRun validates and describes everything but changes nothing.
	DryRun bool
	// Permanent deletes files instead of moving them to the Trash.
	Permanent bool
}

// Engine runs scanners and executes plans.
type Engine struct {
	Env      *Env
	Guard    *Guard
	Scanners []Scanner
	Priv     PrivRunner
	Log      *ActionLog
	// Ignore hides items the user asked not to see again; nil hides nothing.
	Ignore *IgnoreList
}

// Select returns the scanners to run. With explicit ids exactly those run
// (deep and inventory ones included); otherwise all non-deep scanners run,
// plus deep ones when deep is true. Inventory (package list) scanners never
// run unless they are named.
func (e *Engine) Select(ids []string, deep bool) ([]Scanner, error) {
	if len(ids) == 0 {
		var out []Scanner
		for _, s := range e.Scanners {
			info := s.Info()
			if info.Inventory {
				continue
			}
			if deep || !info.Deep {
				out = append(out, s)
			}
		}
		return out, nil
	}
	byID := map[string]Scanner{}
	var known []string
	for _, s := range e.Scanners {
		byID[s.Info().ID] = s
		known = append(known, s.Info().ID)
	}
	var out []Scanner
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		s, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("unknown scanner %q (available: %s)", id, strings.Join(known, ", "))
		}
		seen[id] = true
		out = append(out, s)
	}
	return out, nil
}

// Scan runs the selected scanners concurrently and returns their results in
// scanner order. A failing scanner does not stop the others.
func (e *Engine) Scan(ctx context.Context, ids []string, deep bool) ([]ScanResult, error) {
	sel, err := e.Select(ids, deep)
	if err != nil {
		return nil, err
	}
	results := make([]ScanResult, len(sel))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, s := range sel {
		wg.Add(1)
		go func(i int, s Scanner) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = e.runScanner(ctx, s)
		}(i, s)
	}
	wg.Wait()
	return results, ctx.Err()
}

func (e *Engine) runScanner(ctx context.Context, s Scanner) (res ScanResult) {
	info := s.Info()
	res.Scanner = info
	defer func() {
		if r := recover(); r != nil {
			res.Error = fmt.Sprintf("scanner panicked: %v", r)
		}
	}()
	items, err := s.Scan(ctx, e.Env)
	if err != nil {
		res.Error = err.Error()
	}
	for i := range items {
		if items[i].Scanner == "" {
			items[i].Scanner = info.ID
		}
	}
	if e.Ignore != nil {
		kept := items[:0]
		for _, it := range items {
			if e.Ignore.Has(it.ID) {
				res.Ignored++
				continue
			}
			kept = append(kept, it)
		}
		items = kept
	}
	sort.SliceStable(items, func(a, b int) bool { return items[a].Bytes() > items[b].Bytes() })
	res.Items = items
	return res
}

// Execute carries out items. In dry-run mode it checks each item against the
// safety rules and reports what would happen without changing anything.
func (e *Engine) Execute(ctx context.Context, items []Item, opt ExecOptions) []Outcome {
	out := make([]Outcome, len(items))
	for i, it := range items {
		out[i] = Outcome{ItemID: it.ID, Title: it.Title}
	}
	var privIdx []int
	for i, it := range items {
		if ctx.Err() != nil {
			out[i].Status = StatusSkipped
			out[i].Message = "cancelled"
			continue
		}
		switch it.Action.Kind {
		case ActionReportOnly:
			out[i].Status = StatusSkipped
			out[i].Message = "report only: review and remove manually if you are sure"
		case ActionDeletePath:
			e.doDelete(ctx, it, opt, &out[i])
		case ActionCommand:
			e.doCommand(ctx, it, opt, &out[i])
		case ActionPrivOp:
			privIdx = append(privIdx, i)
		default:
			out[i].Status = StatusFailed
			out[i].Message = "unknown action kind " + string(it.Action.Kind)
		}
	}
	e.doPriv(ctx, items, privIdx, opt, out)

	if !opt.DryRun && e.Log != nil {
		for i, it := range items {
			_ = e.Log.Record(LogEntry{
				Time: time.Now(), ItemID: it.ID, Title: it.Title, Action: it.Action,
				Status: out[i].Status, Freed: out[i].Freed, Trashed: out[i].Trashed,
				Message: out[i].Message, AlsoRemoved: out[i].AlsoRemoved,
			})
		}
	}
	return out
}

func (e *Engine) doDelete(ctx context.Context, it Item, opt ExecOptions, o *Outcome) {
	a := it.Action
	// Path and Paths may be used alone or together; an empty Path is not a path.
	var paths []string
	if a.Path != "" {
		paths = append(paths, a.Path)
	}
	paths = append(paths, a.Paths...)
	permanent := a.Permanent || opt.Permanent
	var failures []string
	for _, p := range paths {
		if opt.DryRun {
			var err error
			switch {
			case a.Contents:
				err = e.Guard.CheckContents(p)
			case a.AppData:
				err = e.Guard.CheckAppData(p)
			default:
				err = e.Guard.Check(p)
			}
			if err == nil && !permanent && !e.Guard.CanTrash(p) {
				err = fmt.Errorf("%w: %s is outside your home folder (use --permanent)", ErrCannotTrash, p)
			}
			if err != nil {
				failures = append(failures, err.Error())
			}
			continue
		}
		r, err := e.Guard.Remove(ctx, p, RemoveOptions{Trash: !permanent, Contents: a.Contents, AppData: a.AppData})
		o.Freed += r.Freed
		o.Trashed += r.Trashed
		if err != nil {
			failures = append(failures, err.Error())
		}
	}
	switch {
	case len(failures) > 0:
		o.Status = StatusFailed
		o.Message = strings.Join(failures, "; ")
	case opt.DryRun:
		o.Status = StatusDryRun
		o.Message = "would " + DescribeAction(Action{Kind: a.Kind, Path: a.Path, Paths: a.Paths, Contents: a.Contents, Permanent: permanent})
	default:
		o.Status = StatusOK
		if o.Trashed > 0 {
			o.Message = "moved to Trash; space is freed when you empty the Trash"
		}
	}
}

func (e *Engine) doCommand(ctx context.Context, it Item, opt ExecOptions, o *Outcome) {
	cmd := it.Action.Cmd
	if len(cmd) == 0 {
		o.Status = StatusFailed
		o.Message = "empty command"
		return
	}
	if !e.Env.Run.Has(cmd[0]) {
		o.Status = StatusFailed
		o.Message = cmd[0] + " is not installed"
		return
	}
	if opt.DryRun {
		o.Status = StatusDryRun
		o.Message = "would " + DescribeAction(it.Action)
		return
	}
	if _, err := e.Env.Run.Run(ctx, cmd[0], cmd[1:]...); err != nil {
		o.Status = StatusFailed
		o.Message = err.Error()
		return
	}
	o.Status = StatusOK
	o.Freed = it.Bytes()
}

const privBatchSize = 50

func (e *Engine) doPriv(ctx context.Context, items []Item, idx []int, opt ExecOptions, out []Outcome) {
	if len(idx) == 0 {
		return
	}
	// group by op, preserving order
	var ops []string
	groups := map[string][]int{}
	for _, i := range idx {
		op := items[i].Action.Op
		if _, ok := groups[op]; !ok {
			ops = append(ops, op)
		}
		groups[op] = append(groups[op], i)
	}
	for _, op := range ops {
		members := groups[op]
		if IsBatchable(op) {
			for start := 0; start < len(members); start += privBatchSize {
				end := start + privBatchSize
				if end > len(members) {
					end = len(members)
				}
				chunk := members[start:end]
				var args []string
				for _, i := range chunk {
					args = append(args, items[i].Action.Args...)
				}
				e.runPriv(ctx, op, args, chunk, items, opt, out)
			}
			continue
		}
		for _, i := range members {
			e.runPriv(ctx, op, items[i].Action.Args, []int{i}, items, opt, out)
		}
	}
}

func (e *Engine) runPriv(ctx context.Context, op string, args []string, members []int, items []Item, opt ExecOptions, out []Outcome) {
	set := func(st Status, msg string) {
		for _, i := range members {
			out[i].Status = st
			out[i].Message = msg
			if st == StatusOK {
				out[i].Freed = items[i].Bytes()
			}
		}
	}
	if e.Priv == nil {
		set(StatusFailed, "no privileged helper is configured")
		return
	}
	if opt.DryRun {
		note := ""
		if p, ok := e.Priv.(PrivPreviewer); ok {
			n, err := p.Preview(ctx, op, args)
			if err != nil {
				set(StatusFailed, err.Error())
				return
			}
			note = n
		} else if c, ok := e.Priv.(PrivChecker); ok {
			if err := c.Check(ctx, op, args); err != nil {
				set(StatusFailed, err.Error())
				return
			}
		}
		msg := "would " + DescribeAction(Action{Kind: ActionPrivOp, Op: op, Args: args})
		if note != "" {
			msg += ". " + note
		}
		set(StatusDryRun, msg)
		return
	}
	// Ask what else the removal will take with it, so it can be shown and
	// recorded for "winnow log --reinstall". Failures surface in Do below.
	var also []string
	if p, ok := e.Priv.(PrivPreviewer); ok {
		if note, err := p.Preview(ctx, op, args); err == nil {
			also = AlsoRemoved(note)
		}
	}
	if err := e.Priv.Do(ctx, op, args); err != nil {
		set(StatusFailed, err.Error())
		return
	}
	msg := ""
	if len(also) > 0 {
		msg = "Also removed: " + strings.Join(also, ", ")
	}
	set(StatusOK, msg)
	for _, i := range members {
		out[i].AlsoRemoved = also
	}
}
