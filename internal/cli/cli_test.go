package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/scanners"
	"github.com/sayam-1705/winnow/internal/testutil"
)

type harness struct {
	app      *App
	out, err *bytes.Buffer
	env      *core.Env
	logPath  string
}

func newHarness(t *testing.T, tty bool, stdin string) *harness {
	t.Helper()
	env, _ := testutil.NewEnv(t)
	logPath := filepath.Join(env.Root, "state", "actions.jsonl")
	h := &harness{out: &bytes.Buffer{}, err: &bytes.Buffer{}, env: env, logPath: logPath}
	h.app = &App{
		Out: h.out, Err: h.err, In: strings.NewReader(stdin),
		Version: "9.9.9", LogPath: logPath,
		ConfigPath: core.ConfigPath(env.Home),
		IsTTY:      func() bool { return tty },
		NewEngine: func(cfg core.Config) (*core.Engine, error) {
			env.Cfg = cfg
			guard := core.NewGuard(env.Root, env.Home, cfg.ScanRoots...)
			ign, err := core.LoadIgnore(core.IgnorePath(env.Home))
			if err != nil {
				return nil, err
			}
			return &core.Engine{
				Env: env, Guard: guard, Scanners: scanners.All(),
				Ignore: ign,
				Log:    core.NewActionLog(logPath),
			}, nil
		},
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.out.Reset()
	h.err.Reset()
	return h.app.Run(context.Background(), args)
}

// seedTmp creates an old file in the fake /tmp and returns its path.
func (h *harness) seedTmp(t *testing.T, name string, size int, ageDays int) string {
	t.Helper()
	p := filepath.Join(h.env.Root, "tmp", name)
	testutil.WriteFile(t, p, size, testutil.DaysAgo(ageDays))
	return p
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestHelpVersionAndUnknown(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run(); code != ExitUsage || !strings.Contains(h.err.String(), "Usage:") {
		t.Errorf("no args = %d %q", code, h.err.String())
	}
	if code := h.run("version"); code != ExitOK || strings.TrimSpace(h.out.String()) != "winnow 9.9.9" {
		t.Errorf("version = %d %q", code, h.out.String())
	}
	if code := h.run("help"); code != ExitOK || !strings.Contains(h.out.String(), "winnow clean") {
		t.Errorf("help = %d", code)
	}
	if code := h.run("frobnicate"); code != ExitUsage || !strings.Contains(h.err.String(), "unknown command") {
		t.Errorf("unknown = %d %q", code, h.err.String())
	}
}

func TestList(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run("list"); code != ExitOK {
		t.Fatalf("list = %d", code)
	}
	for _, id := range []string{"temp", "apt", "kernels", "docker", "logs", "duplicates", "admin"} {
		if !strings.Contains(h.out.String(), id) {
			t.Errorf("list is missing %q:\n%s", id, h.out.String())
		}
	}
	if !strings.Contains(h.out.String(), "deep") {
		t.Error("deep scanners should be labelled")
	}
}

func TestScanText(t *testing.T) {
	h := newHarness(t, false, "")
	h.seedTmp(t, "build-output.tar", 4096, 30)
	if code := h.run("scan", "--only", "temp"); code != ExitOK {
		t.Fatalf("scan = %d, stderr=%s", code, h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"Temporary files", "build-output.tar", "4.0 KiB", "low", "reclaimable", "winnow explain"} {
		if !strings.Contains(out, want) {
			t.Errorf("scan output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "What it is") {
		t.Error("explanations are only printed with --explain")
	}
	h.run("scan", "--only", "temp", "--explain")
	if !strings.Contains(h.out.String(), "What it is:") || !strings.Contains(h.out.String(), "If removed:") {
		t.Errorf("--explain should print explanations:\n%s", h.out.String())
	}
}

func TestScanJSON(t *testing.T) {
	h := newHarness(t, false, "")
	h.seedTmp(t, "a.bin", 100, 30)
	if code := h.run("scan", "--only", "temp", "--json"); code != ExitOK {
		t.Fatalf("scan --json = %d", code)
	}
	var got []struct {
		Scanner struct{ ID string }
		Items   []struct {
			ID         string
			Risk       string
			ActionText string `json:"action_text"`
			Explain    struct {
				What string
			}
		}
		TotalBytes int64 `json:"total_bytes"`
	}
	if err := json.Unmarshal(h.out.Bytes(), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, h.out.String())
	}
	if len(got) != 1 || len(got[0].Items) != 1 {
		t.Fatalf("decoded = %+v", got)
	}
	it := got[0].Items[0]
	if !strings.HasPrefix(it.ID, "temp:") || it.Risk != "low" || it.Explain.What == "" || !strings.Contains(it.ActionText, "delete permanently") {
		t.Errorf("item = %+v", it)
	}
}

func TestScanUnknownScanner(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run("scan", "--only", "nope"); code != ExitFailure || !strings.Contains(h.err.String(), "unknown scanner") {
		t.Errorf("code=%d err=%q", code, h.err.String())
	}
}

func TestExplain(t *testing.T) {
	h := newHarness(t, false, "")
	h.seedTmp(t, "huge.dump", 5000, 40)
	h.run("scan", "--only", "temp", "--json")
	var res []struct{ Items []struct{ ID string } }
	_ = json.Unmarshal(h.out.Bytes(), &res)
	id := res[0].Items[0].ID

	if code := h.run("explain", id); code != ExitOK {
		t.Fatalf("explain = %d, %s", code, h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"huge.dump", "What it is:", "Why it exists:", "If removed:", "How to undo:", "Winnow will:", "delete permanently"} {
		if !strings.Contains(out, want) {
			t.Errorf("explain output missing %q:\n%s", want, out)
		}
	}
	if code := h.run("explain"); code != ExitUsage {
		t.Errorf("explain with no id = %d", code)
	}
	if code := h.run("explain", "notanid"); code != ExitUsage {
		t.Errorf("explain with malformed id = %d", code)
	}
	if code := h.run("explain", "temp:0000000000"); code != ExitFailure || !strings.Contains(h.err.String(), "no item") {
		t.Errorf("explain unknown id = %d %q", code, h.err.String())
	}
}

func TestCleanDryRunChangesNothing(t *testing.T) {
	h := newHarness(t, false, "")
	f := h.seedTmp(t, "x.bin", 1000, 30)
	if code := h.run("clean", "--only", "temp", "--dry-run"); code != ExitOK {
		t.Fatalf("dry run = %d %s", code, h.err.String())
	}
	if !exists(f) {
		t.Error("dry run deleted the file")
	}
	if !strings.Contains(h.out.String(), "Dry run: nothing was changed") || !strings.Contains(h.out.String(), "x.bin") {
		t.Errorf("output:\n%s", h.out.String())
	}
	if es, _ := core.ReadLog(h.logPath, 0); len(es) != 0 {
		t.Error("dry run must not write the action log")
	}
}

func TestCleanRefusesWithoutConfirmationOffTTY(t *testing.T) {
	h := newHarness(t, false, "y\n")
	f := h.seedTmp(t, "x.bin", 1000, 30)
	if code := h.run("clean", "--only", "temp"); code != ExitUsage {
		t.Errorf("code = %d, want usage error", code)
	}
	if !exists(f) || !strings.Contains(h.err.String(), "refusing") {
		t.Error("without a terminal and without --yes nothing may be deleted")
	}
}

func TestCleanInteractiveConfirmation(t *testing.T) {
	h := newHarness(t, true, "n\n")
	f := h.seedTmp(t, "x.bin", 1000, 30)
	if code := h.run("clean", "--only", "temp"); code != ExitOK || !exists(f) || !strings.Contains(h.out.String(), "Cancelled") {
		t.Errorf("answering n must cancel: code=%d exists=%v\n%s", code, exists(f), h.out.String())
	}
	h2 := newHarness(t, true, "y\n")
	f2 := h2.seedTmp(t, "y.bin", 1000, 30)
	if code := h2.run("clean", "--only", "temp"); code != ExitOK || exists(f2) {
		t.Errorf("answering y must clean: code=%d exists=%v\n%s", code, exists(f2), h2.out.String())
	}
}

func TestCleanYesDeletesAndLogs(t *testing.T) {
	h := newHarness(t, false, "")
	old := h.seedTmp(t, "old.bin", 2000, 30)
	fresh := h.seedTmp(t, "fresh.bin", 2000, 1)
	if code := h.run("clean", "--only", "temp", "--yes"); code != ExitOK {
		t.Fatalf("clean = %d %s", code, h.err.String())
	}
	if exists(old) {
		t.Error("old file should be deleted")
	}
	if !exists(fresh) {
		t.Error("fresh file must be left alone")
	}
	if !strings.Contains(h.out.String(), "Freed 2.0 KiB") {
		t.Errorf("summary missing:\n%s", h.out.String())
	}
	if code := h.run("log"); code != ExitOK || !strings.Contains(h.out.String(), "old.bin") || !strings.Contains(h.out.String(), "OK") {
		t.Errorf("log = %d\n%s", code, h.out.String())
	}
}

func TestCleanMaxRiskSelection(t *testing.T) {
	h := newHarness(t, false, "")
	dl := filepath.Join(h.env.Home, "Downloads", "big.iso")
	testutil.WriteFile(t, dl, 3<<20, testutil.DaysAgo(300))
	args := []string{"clean", "--only", "large", "--large-size", "1M", "--yes"}
	// large files are high risk, so the default (low) selects nothing
	if code := h.run(args...); code != ExitOK || !strings.Contains(h.out.String(), "Nothing to clean") || !exists(dl) {
		t.Fatalf("default risk must not select high-risk items: %d\n%s", code, h.out.String())
	}
	if code := h.run(append(args, "--max-risk", "high")...); code != ExitOK || exists(dl) {
		t.Fatalf("--max-risk high should clean it: %d\n%s%s", code, h.out.String(), h.err.String())
	}
	trashed := filepath.Join(h.env.Home, ".local/share/Trash/files/big.iso")
	if !exists(trashed) {
		t.Error("user files go to the Trash by default")
	}
	if !strings.Contains(h.out.String(), "Trash") {
		t.Errorf("output should mention the Trash:\n%s", h.out.String())
	}
}

func TestCleanSelectAndPermanent(t *testing.T) {
	h := newHarness(t, false, "")
	dl := filepath.Join(h.env.Home, "Downloads", "big.iso")
	testutil.WriteFile(t, dl, 3<<20, testutil.DaysAgo(300))
	h.run("scan", "--only", "large", "--large-size", "1M", "--json")
	var res []struct{ Items []struct{ ID string } }
	_ = json.Unmarshal(h.out.Bytes(), &res)
	id := res[0].Items[0].ID

	if code := h.run("clean", "--select", "large:ffffffffff", "--large-size", "1M", "--yes"); code != ExitFailure || !strings.Contains(h.err.String(), "not found") {
		t.Errorf("unknown --select id = %d %q", code, h.err.String())
	}
	if code := h.run("clean", "--select", id, "--large-size", "1M", "--yes", "--permanent"); code != ExitOK {
		t.Fatalf("select clean = %d %s %s", code, h.out.String(), h.err.String())
	}
	if exists(dl) || exists(filepath.Join(h.env.Home, ".local/share/Trash/files/big.iso")) {
		t.Error("--permanent must delete instead of trashing")
	}
}

func TestCleanNothingToDo(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run("clean", "--only", "temp", "--yes"); code != ExitOK || !strings.Contains(h.out.String(), "Nothing to clean") {
		t.Errorf("code=%d out=%q", code, h.out.String())
	}
}

func TestCleanReportOnlyItemsAreNeverCleaned(t *testing.T) {
	h := newHarness(t, false, "")
	tool := filepath.Join(h.env.Root, "opt", "manual-tool", "bin", "tool")
	testutil.WriteFile(t, tool, 100, testutil.DaysAgo(5))
	if code := h.run("clean", "--only", "admin", "--max-risk", "high", "--yes"); code != ExitOK || !exists(tool) {
		t.Errorf("report-only items must never be removed: code=%d\n%s", code, h.out.String())
	}
	id := ""
	h.run("scan", "--only", "admin", "--json")
	var res []struct{ Items []struct{ ID string } }
	_ = json.Unmarshal(h.out.Bytes(), &res)
	if len(res) > 0 && len(res[0].Items) > 0 {
		id = res[0].Items[0].ID
	}
	if id == "" {
		t.Fatal("expected an admin item")
	}
	h.run("clean", "--select", id, "--yes")
	if !exists(tool) {
		t.Error("even when selected explicitly, report-only items are skipped")
	}
}

func TestFlagValidation(t *testing.T) {
	h := newHarness(t, false, "")
	for _, args := range [][]string{
		{"scan", "--journal-keep", "lots"},
		{"scan", "--root", "/definitely/not/here"},
		{"scan", "--tmp-age", "soon"},
		{"scan", "--large-size", "huge"},
		{"clean", "--max-risk", "reckless"},
		{"scan", "--bogus"},
	} {
		if code := h.run(args...); code != ExitUsage {
			t.Errorf("%v = %d, want usage error (stderr %q)", args, code, h.err.String())
		}
	}
}

func TestFlagsReachTheScanners(t *testing.T) {
	h := newHarness(t, false, "")
	h.seedTmp(t, "three-days.bin", 100, 3)
	h.run("scan", "--only", "temp")
	if strings.Contains(h.out.String(), "three-days.bin") {
		t.Error("a 3 day old file is below the default 7 day threshold")
	}
	h.run("scan", "--only", "temp", "--tmp-age", "2d")
	if !strings.Contains(h.out.String(), "three-days.bin") {
		t.Errorf("--tmp-age 2d should list it:\n%s", h.out.String())
	}
}

func TestRootAndExcludeFlags(t *testing.T) {
	h := newHarness(t, false, "")
	data := filepath.Join(h.env.Root, "data")
	testutil.WriteFile(t, filepath.Join(data, "movie.mkv"), 3<<20, testutil.DaysAgo(400))
	testutil.WriteFile(t, filepath.Join(data, "keep", "film.mkv"), 3<<20, testutil.DaysAgo(400))
	h.run("scan", "--only", "large", "--large-size", "1M", "--root", data, "--exclude", filepath.Join(data, "keep"), "--json")
	out := h.out.String()
	if !strings.Contains(out, "movie.mkv") || strings.Contains(out, "film.mkv") {
		t.Errorf("--root/--exclude not applied:\n%s", out)
	}
}

func TestLogEmpty(t *testing.T) {
	h := newHarness(t, false, "")
	if code := h.run("log"); code != ExitOK || !strings.Contains(h.out.String(), "No actions recorded") {
		t.Errorf("log = %d %q", code, h.out.String())
	}
}

func TestGUICommandWiresServe(t *testing.T) {
	h := newHarness(t, false, "")
	var gotAddr string
	var gotOpen bool
	var gotRoots []string
	h.app.ServeGUI = func(_ context.Context, eng *core.Engine, addr string, open bool, _ io.Writer) error {
		gotAddr, gotOpen, gotRoots = addr, open, eng.Env.Cfg.ScanRoots
		return nil
	}
	if code := h.run("gui", "--no-open", "--addr", "127.0.0.1:4567"); code != ExitOK {
		t.Fatalf("gui = %d %s", code, h.err.String())
	}
	if gotAddr != "127.0.0.1:4567" || gotOpen {
		t.Errorf("addr=%q open=%v", gotAddr, gotOpen)
	}
	if code := h.run("gui"); code != ExitOK || gotAddr != "127.0.0.1:0" || !gotOpen {
		t.Errorf("defaults: code=%d addr=%q open=%v", code, gotAddr, gotOpen)
	}
	h.run("gui", "--root", h.env.Root)
	if len(gotRoots) != 1 {
		t.Errorf("config flags must reach the GUI engine, roots=%v", gotRoots)
	}
	h.app.ServeGUI = func(context.Context, *core.Engine, string, bool, io.Writer) error {
		return os.ErrPermission
	}
	if code := h.run("gui"); code != ExitFailure || !strings.Contains(h.err.String(), "permission") {
		t.Errorf("serve error = %d %q", code, h.err.String())
	}
	h.app.ServeGUI = nil
	if code := h.run("gui"); code != ExitFailure {
		t.Errorf("no GUI in build = %d", code)
	}
}
