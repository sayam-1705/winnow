package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseRiskAndJSON(t *testing.T) {
	for in, want := range map[string]Risk{"low": RiskLow, "MEDIUM": RiskMedium, " high ": RiskHigh, "med": RiskMedium} {
		got, err := ParseRisk(in)
		if err != nil || got != want {
			t.Errorf("ParseRisk(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseRisk("extreme"); err == nil {
		t.Error("expected error for unknown risk")
	}
	b, _ := RiskMedium.MarshalText()
	if string(b) != "medium" {
		t.Errorf("MarshalText = %q", b)
	}
	var r Risk
	if err := r.UnmarshalText([]byte("high")); err != nil || r != RiskHigh {
		t.Errorf("UnmarshalText: %v %v", r, err)
	}
}

func TestParseSize(t *testing.T) {
	cases := map[string]int64{
		"0B": 0, "512": 512, "1K": 1024, "1KiB": 1024, "1.5M": 1572864, "2G": 2 << 30,
		"12kB": 12000, "77.8MB": 77800000, "1GB": 1000000000, " 3 MiB ": 3 << 20,
	}
	for in, want := range cases {
		got, err := ParseSize(in)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "12Q", "-5M"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) should fail", bad)
		}
	}
}

func TestFormatSizeAndAge(t *testing.T) {
	if got := FormatSize(1536); got != "1.5 KiB" {
		t.Errorf("FormatSize = %q", got)
	}
	if got := FormatSize(-1); got != "unknown" {
		t.Errorf("FormatSize(-1) = %q", got)
	}
	if got := FormatSize(5); got != "5 B" {
		t.Errorf("FormatSize(5) = %q", got)
	}
	day := 24 * time.Hour
	for d, want := range map[time.Duration]string{
		time.Hour: "less than a day", day: "1 day", 10 * day: "10 days", 120 * day: "4 months", 800 * day: "2 years",
	} {
		if got := FormatAge(d); got != want {
			t.Errorf("FormatAge(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"7d": 7 * 24 * time.Hour, "2w": 14 * 24 * time.Hour, "1y": 365 * 24 * time.Hour,
		"90m": 90 * time.Minute, "1h30m": 90 * time.Minute,
	}
	for in, want := range cases {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseDuration("soon"); err == nil {
		t.Error("expected error")
	}
}

func TestKernelParsing(t *testing.T) {
	good := map[string][2]string{
		"linux-image-6.8.0-45-generic":          {"6.8.0-45", "generic"},
		"linux-headers-6.8.0-45":                {"6.8.0-45", ""},
		"linux-headers-6.8.0-45-generic":        {"6.8.0-45", "generic"},
		"linux-modules-extra-6.8.0-45-generic":  {"6.8.0-45", "generic"},
		"linux-image-unsigned-6.8.0-45-generic": {"6.8.0-45", "generic"},
		"linux-tools-6.8.0-45-lowlatency":       {"6.8.0-45", "lowlatency"},
	}
	for pkg, want := range good {
		v, f, ok := ParseKernelPackage(pkg)
		if !ok || v != want[0] || f != want[1] {
			t.Errorf("ParseKernelPackage(%q) = %q, %q, %v; want %v", pkg, v, f, ok, want)
		}
	}
	for _, meta := range []string{"linux-image-generic", "linux-headers-generic", "linux-firmware", "bash", "linux-libc-dev"} {
		if _, _, ok := ParseKernelPackage(meta); ok {
			t.Errorf("%q must not be treated as a versioned kernel", meta)
		}
	}
	if got := KernelBaseVersion("6.8.0-45-generic"); got != "6.8.0-45" {
		t.Errorf("KernelBaseVersion = %q", got)
	}
	if got := KernelBaseVersion("weird"); got != "" {
		t.Errorf("KernelBaseVersion(weird) = %q", got)
	}
	if CompareKernelVersions("6.8.0-9", "6.8.0-45") >= 0 {
		t.Error("6.8.0-9 must sort below 6.8.0-45 (numeric compare)")
	}
	if CompareKernelVersions("7.0.0-1", "6.14.0-99") <= 0 {
		t.Error("7.0.0-1 must sort above 6.14.0-99")
	}
	if CompareKernelVersions("6.8.0-45", "6.8.0-45") != 0 {
		t.Error("equal versions must compare equal")
	}
}

func TestDescribeAction(t *testing.T) {
	cases := []struct {
		a    Action
		want string
	}{
		{Action{Kind: ActionDeletePath, Path: "/home/u/x"}, "move to Trash: /home/u/x"},
		{Action{Kind: ActionDeletePath, Path: "/tmp/x", Permanent: true}, "delete permanently: /tmp/x"},
		{Action{Kind: ActionDeletePath, Path: "/a", Paths: []string{"/b"}, Contents: true, Permanent: true}, "contents of /a, /b"},
		{Action{Kind: ActionPrivOp, Op: OpAptClean}, "as root: apt-clean"},
		{Action{Kind: ActionCommand, Cmd: []string{"docker", "rm", "abc"}}, "run: docker rm abc"},
		{Action{Kind: ActionReportOnly}, "report only"},
	}
	for _, c := range cases {
		if got := DescribeAction(c.a); !strings.Contains(got, c.want) {
			t.Errorf("DescribeAction(%+v) = %q, want it to contain %q", c.a, got, c.want)
		}
	}
	long := Action{Kind: ActionPrivOp, Op: OpKernelRemove, Args: []string{"1", "2", "3", "4", "5", "6", "7", "8"}}
	if got := DescribeAction(long); !strings.Contains(got, "+2 more") {
		t.Errorf("long arg list not truncated: %q", got)
	}
}

func TestItemHelpers(t *testing.T) {
	low := Item{Risk: RiskLow, Size: 10, Action: Action{Kind: ActionDeletePath}}
	if !low.DefaultSelected() {
		t.Error("low-risk deletable item should be selected by default")
	}
	med := Item{Risk: RiskMedium, Action: Action{Kind: ActionDeletePath}}
	if med.DefaultSelected() {
		t.Error("medium-risk item must not be selected by default")
	}
	rep := Item{Risk: RiskLow, Action: Action{Kind: ActionReportOnly}}
	if rep.DefaultSelected() || !rep.ReportOnly() {
		t.Error("report-only item must never be selected")
	}
	if (Item{Size: SizeUnknown}).Bytes() != 0 {
		t.Error("unknown size counts as zero")
	}
	if TotalBytes([]Item{{Size: 5}, {Size: SizeUnknown}, {Size: 7}}) != 12 {
		t.Error("TotalBytes wrong")
	}
	if !IsBatchable(OpKernelRemove) || IsBatchable(OpAptClean) {
		t.Error("IsBatchable wrong")
	}
}

func TestDirSizeAndNewestMTime(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	newer := time.Now().Add(-1 * time.Hour)
	mustWrite(t, filepath.Join(dir, "a"), 100, old)
	mustWrite(t, filepath.Join(dir, "sub", "b"), 250, newer)
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	size, err := DirSize(context.Background(), dir)
	if err != nil || size != 350 {
		t.Errorf("DirSize = %d, %v; want 350 (symlink must not be counted)", size, err)
	}
	if s, _ := DirSize(context.Background(), filepath.Join(dir, "a")); s != 100 {
		t.Errorf("DirSize(file) = %d", s)
	}
	mt, err := NewestMTime(context.Background(), dir)
	if err != nil || mt.Before(newer.Add(-time.Second)) {
		t.Errorf("NewestMTime = %v, %v", mt, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DirSize(ctx, dir); err == nil {
		t.Error("DirSize should stop on a cancelled context")
	}
}

func TestEnvExcludedAndRoots(t *testing.T) {
	e := &Env{Home: "/home/u", Root: "/"}
	if got := e.Roots(); len(got) != 1 || got[0] != "/home/u" {
		t.Errorf("Roots default = %v", got)
	}
	e.Cfg.ScanRoots = []string{"/data"}
	if got := e.Roots(); got[0] != "/data" {
		t.Errorf("Roots configured = %v", got)
	}
	e.Cfg.Exclude = []string{"/home/u/keep", ""}
	if !e.Excluded("/home/u/keep/file") || !e.Excluded("/home/u/keep") {
		t.Error("expected exclusion")
	}
	if e.Excluded("/home/u/keeper") {
		t.Error("prefix match must respect path boundaries")
	}
	if e.Path("/var/log") != "/var/log" {
		t.Errorf("Path = %q", e.Path("/var/log"))
	}
}

func TestActionLogRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "actions.jsonl")
	if es, err := ReadLog(path, 10); err != nil || es != nil {
		t.Fatalf("missing log should read as empty, got %v %v", es, err)
	}
	l := NewActionLog(path)
	for i, title := range []string{"one", "two", "three"} {
		if err := l.Record(LogEntry{Time: time.Unix(int64(i), 0), Title: title, Status: StatusOK, Freed: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := ReadLog(path, 0)
	if err != nil || len(all) != 3 {
		t.Fatalf("ReadLog all = %d, %v", len(all), err)
	}
	last, _ := ReadLog(path, 2)
	if len(last) != 2 || last[0].Title != "two" || last[1].Title != "three" {
		t.Errorf("ReadLog(2) = %+v", last)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("log permissions = %v, want 0600", fi.Mode().Perm())
	}
	t.Setenv("XDG_STATE_HOME", "/xdg")
	if got := DefaultLogPath("/home/u"); got != "/xdg/winnow/actions.jsonl" {
		t.Errorf("DefaultLogPath = %q", got)
	}
}

func mustWrite(t *testing.T, path string, size int, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestErrorsAreWrapped(t *testing.T) {
	g := NewGuard("/", "/home/u")
	err := g.Check("relative/path")
	if !errors.Is(err, ErrUnsafe) {
		t.Errorf("relative path error = %v, want ErrUnsafe", err)
	}
}
