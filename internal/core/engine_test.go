package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

type stubScanner struct {
	info  core.Info
	items []core.Item
	err   error
	boom  bool
}

func (s stubScanner) Info() core.Info { return s.info }
func (s stubScanner) Scan(context.Context, *core.Env) ([]core.Item, error) {
	if s.boom {
		panic("kaboom")
	}
	return s.items, s.err
}

type fakePriv struct {
	calls    []string
	argsSeen [][]string
	checks   int
	failOp   string
}

func (f *fakePriv) Do(_ context.Context, op string, args []string) error {
	f.calls = append(f.calls, op)
	f.argsSeen = append(f.argsSeen, args)
	if op == f.failOp {
		return errors.New("authentication cancelled")
	}
	return nil
}

func (f *fakePriv) Check(_ context.Context, op string, args []string) error {
	f.checks++
	if op == "bad-op" {
		return errors.New("refused by helper")
	}
	return nil
}

func newEngine(t *testing.T, scs ...core.Scanner) (*core.Engine, *testutil.FakeRunner, *fakePriv) {
	t.Helper()
	env, fr := testutil.NewEnv(t)
	fp := &fakePriv{}
	return &core.Engine{
		Env:      env,
		Guard:    core.NewGuard(env.Root, env.Home),
		Scanners: scs,
		Priv:     fp,
		Log:      core.NewActionLog(filepath.Join(env.Root, "log", "actions.jsonl")),
	}, fr, fp
}

func TestSelectAndScan(t *testing.T) {
	quick := stubScanner{info: core.Info{ID: "quick"}, items: []core.Item{{ID: "q:small", Size: 1}, {ID: "q:big", Size: 100}}}
	deep := stubScanner{info: core.Info{ID: "deep", Deep: true}, items: []core.Item{{ID: "d:1", Size: 5}}}
	eng, _, _ := newEngine(t, quick, deep)

	sel, err := eng.Select(nil, false)
	if err != nil || len(sel) != 1 || sel[0].Info().ID != "quick" {
		t.Fatalf("default selection = %v, %v", sel, err)
	}
	if sel, _ = eng.Select(nil, true); len(sel) != 2 {
		t.Errorf("deep selection = %d scanners", len(sel))
	}
	if sel, _ = eng.Select([]string{"deep", "deep", " "}, false); len(sel) != 1 {
		t.Errorf("named deep scanner should run once, got %d", len(sel))
	}
	if _, err = eng.Select([]string{"nope"}, false); err == nil || !strings.Contains(err.Error(), "quick, deep") {
		t.Errorf("unknown scanner error should list the known ones, got %v", err)
	}

	res, err := eng.Scan(context.Background(), nil, true)
	if err != nil || len(res) != 2 {
		t.Fatalf("Scan = %v, %v", res, err)
	}
	if res[0].Items[0].ID != "q:big" {
		t.Errorf("items must be sorted largest first, got %+v", res[0].Items)
	}
	if res[0].Items[0].Scanner != "quick" {
		t.Errorf("engine should fill in the scanner id, got %q", res[0].Items[0].Scanner)
	}
}

func TestScanSurvivesFailingAndPanickingScanners(t *testing.T) {
	good := stubScanner{info: core.Info{ID: "good"}, items: []core.Item{{ID: "g:1"}}}
	bad := stubScanner{info: core.Info{ID: "bad"}, err: errors.New("disk on fire")}
	boom := stubScanner{info: core.Info{ID: "boom"}, boom: true}
	eng, _, _ := newEngine(t, good, bad, boom)
	res, err := eng.Scan(context.Background(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res[0].Items) != 1 || res[0].Error != "" {
		t.Errorf("good scanner affected: %+v", res[0])
	}
	if res[1].Error != "disk on fire" {
		t.Errorf("bad scanner error = %q", res[1].Error)
	}
	if !strings.Contains(res[2].Error, "panicked") {
		t.Errorf("panic not captured: %q", res[2].Error)
	}
}

func TestScanCancelled(t *testing.T) {
	eng, _, _ := newEngine(t, stubScanner{info: core.Info{ID: "a"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := eng.Scan(ctx, nil, false); err == nil {
		t.Error("cancelled scan should report the context error")
	}
}

func TestExecuteDryRunChangesNothing(t *testing.T) {
	eng, _, fp := newEngine(t)
	f := filepath.Join(eng.Env.Home, ".cache", "x", "data")
	testutil.WriteFile(t, f, 100, testutil.DaysAgo(1))
	items := []core.Item{
		{ID: "a", Title: "cache", Action: core.Action{Kind: core.ActionDeletePath, Path: filepath.Dir(f), Permanent: true}},
		{ID: "b", Title: "apt", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptClean}},
		{ID: "c", Title: "bad", Action: core.Action{Kind: core.ActionPrivOp, Op: "bad-op"}},
		{ID: "d", Title: "report", Action: core.Action{Kind: core.ActionReportOnly}},
		{ID: "e", Title: "protected", Action: core.Action{Kind: core.ActionDeletePath, Path: filepath.Join(eng.Env.Root, "etc", "passwd")}},
	}
	out := eng.Execute(context.Background(), items, core.ExecOptions{DryRun: true})
	want := []core.Status{core.StatusDryRun, core.StatusDryRun, core.StatusFailed, core.StatusSkipped, core.StatusFailed}
	for i, w := range want {
		if out[i].Status != w {
			t.Errorf("item %s status = %s (%s), want %s", items[i].ID, out[i].Status, out[i].Message, w)
		}
	}
	if _, err := os.Stat(f); err != nil {
		t.Error("dry run deleted a file")
	}
	if len(fp.calls) != 0 {
		t.Errorf("dry run must not run privileged operations, ran %v", fp.calls)
	}
	if fp.checks == 0 {
		t.Error("dry run should still ask the helper to validate")
	}
	if entries, _ := core.ReadLog(filepath.Join(eng.Env.Root, "log", "actions.jsonl"), 0); len(entries) != 0 {
		t.Error("dry runs must not be written to the action log")
	}
}

func TestExecuteDeleteTrashVersusPermanent(t *testing.T) {
	eng, _, _ := newEngine(t)
	dl := filepath.Join(eng.Env.Home, "Downloads")
	trashFile := filepath.Join(dl, "a.iso")
	permFile := filepath.Join(dl, "b.iso")
	testutil.WriteFile(t, trashFile, 300, testutil.DaysAgo(200))
	testutil.WriteFile(t, permFile, 200, testutil.DaysAgo(200))
	out := eng.Execute(context.Background(), []core.Item{
		{ID: "t", Title: "trash me", Size: 300, Action: core.Action{Kind: core.ActionDeletePath, Path: trashFile}},
		{ID: "p", Title: "delete me", Size: 200, Action: core.Action{Kind: core.ActionDeletePath, Path: permFile, Permanent: true}},
	}, core.ExecOptions{})
	if out[0].Status != core.StatusOK || out[0].Trashed != 300 || out[0].Freed != 0 {
		t.Errorf("trash outcome = %+v", out[0])
	}
	if !strings.Contains(out[0].Message, "Trash") {
		t.Errorf("message should mention the Trash: %q", out[0].Message)
	}
	if out[1].Status != core.StatusOK || out[1].Freed != 200 {
		t.Errorf("permanent outcome = %+v", out[1])
	}
	entries, _ := core.ReadLog(filepath.Join(eng.Env.Root, "log", "actions.jsonl"), 0)
	if len(entries) != 2 {
		t.Errorf("expected 2 log entries, got %d", len(entries))
	}
}

func TestExecutePermanentOptionOverridesTrash(t *testing.T) {
	eng, _, _ := newEngine(t)
	f := filepath.Join(eng.Env.Home, "Downloads", "x.bin")
	testutil.WriteFile(t, f, 50, testutil.DaysAgo(1))
	out := eng.Execute(context.Background(), []core.Item{
		{ID: "x", Action: core.Action{Kind: core.ActionDeletePath, Path: f}},
	}, core.ExecOptions{Permanent: true})
	if out[0].Freed != 50 || out[0].Trashed != 0 {
		t.Errorf("outcome = %+v", out[0])
	}
}

func TestExecuteTmpFileNeedsPermanent(t *testing.T) {
	eng, _, _ := newEngine(t)
	f := filepath.Join(eng.Env.Root, "tmp", "scratch")
	testutil.WriteFile(t, f, 10, testutil.DaysAgo(30))
	item := core.Item{ID: "s", Action: core.Action{Kind: core.ActionDeletePath, Path: f}}
	out := eng.Execute(context.Background(), []core.Item{item}, core.ExecOptions{DryRun: true})
	if out[0].Status != core.StatusFailed || !strings.Contains(out[0].Message, "permanent") {
		t.Errorf("dry run should explain that --permanent is needed: %+v", out[0])
	}
}

func TestExecuteCommands(t *testing.T) {
	eng, fr, _ := newEngine(t)
	fr.On("docker rm abc123", "")
	fr.OnErr("docker rm fail1", errors.New("No such container"))
	items := []core.Item{
		{ID: "1", Size: 77, Action: core.Action{Kind: core.ActionCommand, Cmd: []string{"docker", "rm", "abc123"}}},
		{ID: "2", Action: core.Action{Kind: core.ActionCommand, Cmd: []string{"docker", "rm", "fail1"}}},
		{ID: "3", Action: core.Action{Kind: core.ActionCommand, Cmd: []string{"podman", "rm", "x"}}},
		{ID: "4", Action: core.Action{Kind: core.ActionCommand}},
	}
	out := eng.Execute(context.Background(), items, core.ExecOptions{})
	if out[0].Status != core.StatusOK || out[0].Freed != 77 {
		t.Errorf("command ok outcome = %+v", out[0])
	}
	if out[1].Status != core.StatusFailed || !strings.Contains(out[1].Message, "No such container") {
		t.Errorf("command failure outcome = %+v", out[1])
	}
	if out[2].Status != core.StatusFailed || !strings.Contains(out[2].Message, "not installed") {
		t.Errorf("missing tool outcome = %+v", out[2])
	}
	if out[3].Status != core.StatusFailed {
		t.Errorf("empty command outcome = %+v", out[3])
	}
	dry := eng.Execute(context.Background(), items[:1], core.ExecOptions{DryRun: true})
	if dry[0].Status != core.StatusDryRun {
		t.Errorf("dry-run command = %+v", dry[0])
	}
	for _, c := range fr.Calls {
		if c == "docker rm abc123" {
			// only the real run may have executed it, exactly once
			continue
		}
	}
	count := 0
	for _, c := range fr.Calls {
		if c == "docker rm abc123" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("docker rm abc123 ran %d times, want exactly 1 (dry run must not run it)", count)
	}
}

func TestExecuteBatchesPrivilegedOps(t *testing.T) {
	eng, _, fp := newEngine(t)
	items := []core.Item{
		{ID: "k1", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpKernelRemove, Args: []string{"linux-image-6.8.0-40-generic", "linux-headers-6.8.0-40"}}},
		{ID: "k2", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpKernelRemove, Args: []string{"linux-image-6.8.0-41-generic"}}},
		{ID: "c", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptClean}},
		{ID: "a", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptAutoremove}},
	}
	out := eng.Execute(context.Background(), items, core.ExecOptions{})
	for _, o := range out {
		if o.Status != core.StatusOK {
			t.Errorf("%s = %+v", o.ItemID, o)
		}
	}
	if len(fp.calls) != 3 {
		t.Fatalf("expected 3 privileged calls (kernels merged), got %v", fp.calls)
	}
	if fp.calls[0] != core.OpKernelRemove || len(fp.argsSeen[0]) != 3 {
		t.Errorf("kernel call = %s %v, want 3 merged args", fp.calls[0], fp.argsSeen[0])
	}
}

func TestExecuteBatchChunking(t *testing.T) {
	eng, _, fp := newEngine(t)
	var items []core.Item
	for i := 0; i < 120; i++ {
		items = append(items, core.Item{ID: string(rune('a' + i%26)), Action: core.Action{
			Kind: core.ActionPrivOp, Op: core.OpDpkgPurgeRC, Args: []string{"pkg"},
		}})
	}
	eng.Execute(context.Background(), items, core.ExecOptions{})
	if len(fp.calls) != 3 { // 50 + 50 + 20
		t.Errorf("120 batchable items should need 3 calls, got %d", len(fp.calls))
	}
}

func TestExecutePrivFailureAndMissingHelper(t *testing.T) {
	eng, _, fp := newEngine(t)
	fp.failOp = core.OpAptClean
	out := eng.Execute(context.Background(), []core.Item{
		{ID: "c", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptClean}},
		{ID: "a", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptAutoremove}},
	}, core.ExecOptions{})
	if out[0].Status != core.StatusFailed || !strings.Contains(out[0].Message, "cancelled") {
		t.Errorf("failed op = %+v", out[0])
	}
	if out[1].Status != core.StatusOK {
		t.Errorf("one failure must not stop later items: %+v", out[1])
	}
	eng.Priv = nil
	out = eng.Execute(context.Background(), []core.Item{{ID: "x", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptClean}}}, core.ExecOptions{})
	if out[0].Status != core.StatusFailed {
		t.Errorf("missing helper = %+v", out[0])
	}
}

func TestExecuteCancelledSkipsEverything(t *testing.T) {
	eng, _, _ := newEngine(t)
	f := filepath.Join(eng.Env.Home, "Downloads", "z")
	testutil.WriteFile(t, f, 5, testutil.DaysAgo(1))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := eng.Execute(ctx, []core.Item{{ID: "z", Action: core.Action{Kind: core.ActionDeletePath, Path: f, Permanent: true}}}, core.ExecOptions{})
	if out[0].Status != core.StatusSkipped {
		t.Errorf("cancelled outcome = %+v", out[0])
	}
	if _, err := os.Stat(f); err != nil {
		t.Error("cancelled run must not delete")
	}
}

func TestExecuteUnknownActionKind(t *testing.T) {
	eng, _, _ := newEngine(t)
	out := eng.Execute(context.Background(), []core.Item{{ID: "?", Action: core.Action{Kind: "rm_rf_slash"}}}, core.ExecOptions{})
	if out[0].Status != core.StatusFailed {
		t.Errorf("unknown action kind must fail, got %+v", out[0])
	}
}

func TestDeleteWithOnlyPathsAndDescription(t *testing.T) {
	// Actions may list their folders in Paths alone (the app cache scanner does)
	eng, _, _ := newEngine(t)
	a := filepath.Join(eng.Env.Home, "a-cache")
	b := filepath.Join(eng.Env.Home, "b-cache")
	testutil.WriteFile(t, filepath.Join(a, "f"), 100, testutil.DaysAgo(1))
	testutil.WriteFile(t, filepath.Join(b, "f"), 100, testutil.DaysAgo(1))
	act := core.Action{Kind: core.ActionDeletePath, Paths: []string{a, b}, Permanent: true}
	if d := core.DescribeAction(act); strings.Contains(d, ": ,") || !strings.Contains(d, a+", "+b) {
		t.Errorf("description = %q", d)
	}
	out := eng.Execute(context.Background(), []core.Item{{ID: "x", Title: "caches", Action: act}}, core.ExecOptions{})
	if out[0].Status != core.StatusOK {
		t.Fatalf("outcome = %+v", out[0])
	}
	for _, p := range []string{a, b} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should be gone", p)
		}
	}
}
