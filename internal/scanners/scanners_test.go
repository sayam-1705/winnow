package scanners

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

func scan(t *testing.T, s core.Scanner, env *core.Env) []core.Item {
	t.Helper()
	items, err := s.Scan(context.Background(), env)
	if err != nil {
		t.Fatalf("%s: %v", s.Info().ID, err)
	}
	return items
}

func find(items []core.Item, substr string) *core.Item {
	for i := range items {
		if strings.Contains(items[i].Title, substr) || strings.Contains(items[i].Path, substr) {
			return &items[i]
		}
	}
	return nil
}

// assertExplained checks the "explain this item" promise for every item.
func assertExplained(t *testing.T, items []core.Item) {
	t.Helper()
	for _, it := range items {
		e := it.Explain
		if e.What == "" || e.Why == "" || e.IfRemoved == "" || e.Undo == "" {
			t.Errorf("item %q has an incomplete explanation: %+v", it.Title, e)
		}
		if strings.Contains(e.What+e.Why+e.IfRemoved+e.Undo, "{") {
			t.Errorf("item %q has an unreplaced placeholder: %+v", it.Title, e)
		}
		if it.ID == "" || it.Scanner == "" {
			t.Errorf("item %q is missing an id or scanner: %+v", it.Title, it)
		}
		if it.Action.Kind == "" {
			t.Errorf("item %q has no action", it.Title)
		}
	}
}

func TestRegistry(t *testing.T) {
	all := All()
	ids := map[string]bool{}
	deep, inventory := 0, 0
	for _, s := range all {
		i := s.Info()
		if i.ID == "" || i.Name == "" || i.Description == "" {
			t.Errorf("scanner %T has incomplete info %+v", s, i)
		}
		if ids[i.ID] {
			t.Errorf("duplicate scanner id %q", i.ID)
		}
		ids[i.ID] = true
		if i.Deep {
			deep++
		}
		if i.Inventory {
			inventory++
			if i.Deep {
				t.Errorf("inventory scanner %s must not also be deep", i.ID)
			}
		}
	}
	for _, want := range []string{"temp", "usercache", "trash", "apt", "kernels", "snap", "flatpak", "docker", "logs", "devcache", "projects", "large", "duplicates", "admin", "pkg-apt", "pkg-npm", "pkg-pnpm", "pkg-pip", "app-deb", "app-snap", "app-flatpak", "appcache"} {
		if !ids[want] {
			t.Errorf("scanner %q missing from the registry", want)
		}
	}
	if inventory != 7 {
		t.Errorf("expected 7 inventory scanners (4 package lists, 3 application lists), got %d", inventory)
	}
	if deep != 3 {
		t.Errorf("expected 3 deep scanners (projects, large, duplicates), got %d", deep)
	}
}

func TestEveryScannerSurvivesAnEmptySystem(t *testing.T) {
	for _, s := range All() {
		env, _ := testutil.NewEnv(t)
		items, err := s.Scan(context.Background(), env)
		if err != nil {
			t.Errorf("%s on an empty system: %v", s.Info().ID, err)
		}
		if len(items) != 0 {
			t.Errorf("%s invented items on an empty system: %+v", s.Info().ID, items)
		}
	}
}

func TestItemIDsAreStableAndDistinct(t *testing.T) {
	if itemID("a", "x") != itemID("a", "x") {
		t.Error("ids must be deterministic")
	}
	if itemID("a", "x") == itemID("a", "y") || itemID("a", "x") == itemID("b", "x") {
		t.Error("different inputs must give different ids")
	}
	if !strings.HasPrefix(itemID("apt", "x"), "apt:") {
		t.Error("ids must start with the scanner id")
	}
}

// -------------------------------------------------------------------- temp

func TestTempScanner(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	tmp := filepath.Join(env.Root, "tmp")
	testutil.WriteFile(t, filepath.Join(tmp, "old.tar"), 2000, testutil.DaysAgo(30))
	testutil.WriteFile(t, filepath.Join(tmp, "fresh.log"), 100, testutil.DaysAgo(1))
	testutil.WriteFile(t, filepath.Join(tmp, "olddir", "a"), 500, testutil.DaysAgo(40))
	testutil.Mkdir(t, filepath.Join(tmp, "olddir"), testutil.DaysAgo(40))
	testutil.WriteFile(t, filepath.Join(tmp, "busydir", "old"), 500, testutil.DaysAgo(40))
	testutil.WriteFile(t, filepath.Join(tmp, "busydir", "new"), 5, testutil.DaysAgo(0))
	testutil.WriteFile(t, filepath.Join(tmp, "systemd-private-abc", "x"), 5, testutil.DaysAgo(90))
	testutil.Mkdir(t, filepath.Join(tmp, "systemd-private-abc"), testutil.DaysAgo(90))
	testutil.WriteFile(t, filepath.Join(env.Root, "var", "tmp", "stale"), 70, testutil.DaysAgo(100))

	items := scan(t, tempScanner{}, env)
	assertExplained(t, items)
	if find(items, "old.tar") == nil || find(items, "olddir") == nil || find(items, "stale") == nil {
		t.Errorf("old entries missing: %+v", items)
	}
	for _, mustNot := range []string{"fresh.log", "busydir", "systemd-private"} {
		if find(items, mustNot) != nil {
			t.Errorf("%s must not be listed", mustNot)
		}
	}
	old := find(items, "old.tar")
	if old.Size != 2000 || old.Risk != core.RiskLow || !old.Action.Permanent {
		t.Errorf("old.tar = %+v", old)
	}
	if !strings.Contains(old.Explain.What, "30 days") {
		t.Errorf("explanation should state the age: %q", old.Explain.What)
	}
	if items[0].Bytes() < items[len(items)-1].Bytes() {
		t.Error("items should be sorted largest first")
	}
}

func TestTempScannerHonoursAgeAndExclude(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	tmp := filepath.Join(env.Root, "tmp")
	testutil.WriteFile(t, filepath.Join(tmp, "a"), 10, testutil.DaysAgo(3))
	testutil.WriteFile(t, filepath.Join(tmp, "b"), 10, testutil.DaysAgo(30))
	env.Cfg.TmpAge = 24 * 60 * 60 * 1e9 // 1 day
	if got := scan(t, tempScanner{}, env); len(got) != 2 {
		t.Errorf("with a 1 day threshold both files count, got %d", len(got))
	}
	env.Cfg.Exclude = []string{filepath.Join(tmp, "b")}
	if got := scan(t, tempScanner{}, env); len(got) != 1 || got[0].Title != "a" {
		t.Errorf("exclude not honoured: %+v", got)
	}
}

// --------------------------------------------------------------- user caches

func TestUserCacheAndTrashScanners(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	cache := filepath.Join(env.Home, ".cache")
	testutil.WriteFile(t, filepath.Join(cache, "thumbnails", "large", "a.png"), 3<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(cache, "google-chrome", "Default", "Cache", "f"), 2<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(cache, "someapp", "blob"), 5<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(cache, "tiny", "blob"), 100, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(cache, "pip", "wheel"), 9<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(cache, "winnow", "x"), 9<<20, testutil.DaysAgo(5))

	items := scan(t, userCacheScanner{}, env)
	assertExplained(t, items)
	if len(items) != 3 {
		t.Fatalf("want thumbnails, chrome and someapp, got %d: %+v", len(items), items)
	}
	if find(items, "pip") != nil || find(items, "winnow") != nil || find(items, "tiny") != nil {
		t.Error("pip belongs to devcache, winnow is ours and tiny is too small")
	}
	if th := find(items, "thumbnails"); th == nil || !strings.Contains(th.Explain.What, "preview") {
		t.Errorf("thumbnails should have its own explanation: %+v", th)
	}
	if ch := find(items, "google-chrome"); ch == nil || !strings.Contains(ch.Explain.What, "web cache") {
		t.Errorf("browser cache should have its own explanation: %+v", ch)
	}

	trash := filepath.Join(env.Home, ".local", "share", "Trash")
	if got := scan(t, trashScanner{}, env); len(got) != 0 {
		t.Error("an empty or missing Trash has nothing to clean")
	}
	testutil.WriteFile(t, filepath.Join(trash, "files", "old.iso"), 4096, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(trash, "info", "old.iso.trashinfo"), 20, testutil.DaysAgo(5))
	tr := scan(t, trashScanner{}, env)
	assertExplained(t, tr)
	if len(tr) != 1 || tr[0].Size != 4096 || !tr[0].Action.Contents || len(tr[0].Action.Paths) != 1 {
		t.Errorf("trash item = %+v", tr)
	}
}

// ---------------------------------------------------------------------- apt

const dpkgOut = `ii  bash 1864
ii  linux-image-6.8.0-40-generic 14000
ii  linux-headers-6.8.0-40 20000
ii  linux-headers-6.8.0-40-generic 3000
ii  linux-modules-6.8.0-40-generic 90000
ii  linux-image-6.8.0-45-generic 14500
ii  linux-headers-6.8.0-45-generic 3000
ii  linux-image-6.8.0-50-generic 14500
ii  linux-headers-6.8.0-50-generic 3000
ii  linux-image-6.8.0-38-generic 14000
rc  linux-image-6.8.0-30-generic 0
rc  oldtool 120
ii  linux-image-generic 12
ii  linux-firmware 400000
`

const aptSim = `Reading package lists...
Building dependency tree...
The following packages will be REMOVED:
  libfoo1 libbar2
0 upgraded, 0 newly installed, 2 to remove and 0 not upgraded.
Remv libfoo1 [1.2-1]
Remv libbar2 [3.4-2]
After this operation, 12.5 MB disk space will be freed.
`

func TestAptScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("apt-get -s autoremove", aptSim)
	fr.On("dpkg-query -W "+dpkgFormat, dpkgOut)
	testutil.WriteFile(t, filepath.Join(env.Root, "var/cache/apt/archives/foo_1.deb"), 4000, testutil.DaysAgo(3))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/cache/apt/archives/lock"), 0, testutil.DaysAgo(3))

	items := scan(t, aptScanner{}, env)
	assertExplained(t, items)

	auto := find(items, "unused packages")
	if auto == nil || auto.Size != 12500000 || auto.Action.Op != core.OpAptAutoremove || auto.Risk != core.RiskMedium {
		t.Fatalf("autoremove item = %+v", auto)
	}
	if len(auto.Detail) != 2 || auto.Detail[0] != "libfoo1" {
		t.Errorf("autoremove detail = %v", auto.Detail)
	}
	cache := find(items, "Downloaded package files")
	if cache == nil || cache.Size != 4000 || cache.Action.Op != core.OpAptClean {
		t.Errorf("cache item = %+v", cache)
	}
	rc := find(items, "oldtool")
	if rc == nil || rc.Action.Op != core.OpDpkgPurgeRC || rc.Action.Args[0] != "oldtool" {
		t.Errorf("rc item = %+v", rc)
	}
	if find(items, "bash") != nil || find(items, "linux-firmware") != nil {
		t.Error("installed packages must not be offered as leftover configs")
	}
}

func TestAptScannerNothingToDo(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("apt-get -s autoremove", "Reading package lists...\n0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	fr.On("dpkg-query -W "+dpkgFormat, "ii  bash 1864\n")
	if items := scan(t, aptScanner{}, env); len(items) != 0 {
		t.Errorf("expected nothing, got %+v", items)
	}
}

func TestAptScannerReportsToolFailure(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.OnErr("apt-get -s autoremove", errors.New("E: Could not open lock file"))
	fr.On("dpkg-query -W "+dpkgFormat, "ii  bash 1864\n")
	_, err := aptScanner{}.Scan(context.Background(), env)
	if err == nil || !strings.Contains(err.Error(), "lock file") {
		t.Errorf("err = %v", err)
	}
}

// ------------------------------------------------------------------ kernels

func TestKernelScannerKeepsRunningAndNewest(t *testing.T) {
	env, fr := testutil.NewEnv(t) // running 6.8.0-45-generic
	fr.On("dpkg-query -W "+dpkgFormat, dpkgOut)
	items := scan(t, kernelScanner{}, env)
	assertExplained(t, items)

	if len(items) != 2 {
		t.Fatalf("want 6.8.0-40 and 6.8.0-38 offered, got %d: %+v", len(items), items)
	}
	if find(items, "6.8.0-45") != nil {
		t.Error("the RUNNING kernel must never be offered")
	}
	if find(items, "6.8.0-50") != nil {
		t.Error("the NEWEST installed kernel must be kept as the fallback")
	}
	if find(items, "6.8.0-30") != nil {
		t.Error("an rc kernel is not installed; it is handled as a leftover config")
	}
	k40 := find(items, "6.8.0-40")
	if k40 == nil {
		t.Fatal("6.8.0-40 missing")
	}
	if len(k40.Action.Args) != 4 {
		t.Errorf("all four 6.8.0-40 packages should go together, got %v", k40.Action.Args)
	}
	if want := int64(14000+20000+3000+90000) * 1024; k40.Size != want {
		t.Errorf("size = %d, want %d", k40.Size, want)
	}
	for _, a := range k40.Action.Args {
		if strings.Contains(a, "6.8.0-45") {
			t.Errorf("running kernel package %s leaked into the action", a)
		}
	}
}

func TestKernelScannerRunningIsNewest(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	env.Kernel = "6.8.0-50-generic"
	fr.On("dpkg-query -W "+dpkgFormat, dpkgOut)
	items := scan(t, kernelScanner{}, env)
	if find(items, "6.8.0-50") != nil || find(items, "6.8.0-45") != nil {
		// 45 is then neither running nor newest, so it IS offered; 50 is not.
		if find(items, "6.8.0-50") != nil {
			t.Error("running kernel offered")
		}
	}
	if find(items, "6.8.0-45") == nil {
		t.Error("45 is neither running nor newest here and should be offered")
	}
}

func TestKernelScannerNeedsKnownRunningKernel(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	env.Kernel = ""
	fr.On("dpkg-query -W "+dpkgFormat, dpkgOut)
	items, err := kernelScanner{}.Scan(context.Background(), env)
	if err == nil || len(items) != 0 {
		t.Errorf("with no known running kernel nothing may be offered: %v %v", items, err)
	}
}

// --------------------------------------------------------------------- snap

const snapList = `Name    Version  Rev   Tracking       Publisher  Notes
core22  20240111 1380  latest/stable  canonical  base
core22  20231123 1033  latest/stable  canonical  base,disabled
firefox 125.0    3836  latest/stable  mozilla    -
firefox 124.0    3779  latest/stable  mozilla    disabled
`

func TestParseSnapList(t *testing.T) {
	revs := parseSnapList(snapList)
	if len(revs) != 2 || revs[0] != (snapRev{"core22", "1033"}) || revs[1] != (snapRev{"firefox", "3779"}) {
		t.Errorf("parseSnapList = %+v", revs)
	}
	if len(parseSnapList("")) != 0 {
		t.Error("empty output should parse to nothing")
	}
}

func TestSnapScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("snap list --all", snapList)
	testutil.WriteFile(t, filepath.Join(env.Root, "var/lib/snapd/snaps/firefox_3779.snap"), 9000, testutil.DaysAgo(60))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/lib/snapd/cache/abc123"), 7000, testutil.DaysAgo(60))
	items := scan(t, snapScanner{}, env)
	assertExplained(t, items)
	ff := find(items, "firefox")
	if ff == nil || ff.Size != 9000 || ff.Action.Args[1] != "3779" {
		t.Errorf("firefox item = %+v", ff)
	}
	if core22 := find(items, "core22"); core22 == nil || core22.Size != core.SizeUnknown {
		t.Errorf("a revision whose file is missing has unknown size: %+v", core22)
	}
	cache := find(items, "snapd download cache")
	if cache == nil || cache.Size != 7000 || cache.Action.Op != core.OpDeleteSystemPath {
		t.Errorf("cache item = %+v", cache)
	}
	if find(items, "3836") != nil {
		t.Error("the active revision must not be offered")
	}
}

// ------------------------------------------------------------------ flatpak

const flatpakOut = `Found 2 unused runtimes. Uninstall?

 ID                                  Branch  Op
 1. org.freedesktop.Platform.GL.default  23.08  r
 2. org.gnome.Platform                   44     r

Uninstall cancelled.
`

func TestParseFlatpakUnused(t *testing.T) {
	refs := parseFlatpakUnused(flatpakOut)
	if len(refs) != 2 || refs[0] != "org.freedesktop.Platform.GL.default 23.08" {
		t.Errorf("refs = %v", refs)
	}
	if len(parseFlatpakUnused("Nothing unused to uninstall\n")) != 0 {
		t.Error("nothing unused should parse to no refs")
	}
}

func TestFlatpakScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.OnErr("flatpak uninstall --unused --assumeno", errors.New("exit status 1"))
	// A declined prompt exits non-zero with no output: that is a real failure.
	if _, err := (flatpakScanner{}).Scan(context.Background(), env); err == nil {
		t.Error("an error with no output should be reported")
	}
	env2, fr2 := testutil.NewEnv(t)
	fr2.On("flatpak uninstall --unused --assumeno", flatpakOut)
	items := scan(t, flatpakScanner{}, env2)
	assertExplained(t, items)
	if len(items) != 1 || items[0].Action.Kind != core.ActionCommand || len(items[0].Detail) != 2 {
		t.Errorf("items = %+v", items)
	}
	env3, fr3 := testutil.NewEnv(t)
	fr3.On("flatpak uninstall --unused --assumeno", "Nothing unused to uninstall\n")
	if got := scan(t, flatpakScanner{}, env3); len(got) != 0 {
		t.Errorf("nothing unused should give no item, got %+v", got)
	}
}

// ------------------------------------------------------------------- docker

func dockerKey(args []string) string { return "docker " + strings.Join(args, " ") }

func TestDockerScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On(dockerKey(dockerPsArgs), "abc123|web|nginx:1.25|0B (virtual 187MB)\ndef456|old-db|postgres:15|12.3kB (virtual 400MB)\n")
	fr.On(dockerKey(dockerImgArgs), "sha111|77.8MB\n")
	fr.On(dockerKey(dockerVolArgs), "pgdata\n")
	fr.On(dockerKey(dockerDfArgs), "Images|1GB (50%)\nContainers|0B (0%)\nBuild Cache|1.2GB (100%)\n")

	items := scan(t, dockerScanner{}, env)
	assertExplained(t, items)
	if len(items) != 5 {
		t.Fatalf("want 2 containers + image + volume + build cache, got %d: %+v", len(items), items)
	}
	web := find(items, "web")
	if web == nil || web.Action.Cmd[1] != "rm" || web.Action.Cmd[2] != "abc123" || web.Risk != core.RiskMedium {
		t.Errorf("container item = %+v", web)
	}
	if db := find(items, "old-db"); db == nil || db.Size != 12300 {
		t.Errorf("container size should come from the writable layer: %+v", db)
	}
	if img := find(items, "sha111"); img == nil || img.Size != 77800000 || img.Risk != core.RiskLow {
		t.Errorf("image item = %+v", img)
	}
	vol := find(items, "pgdata")
	if vol == nil || vol.Risk != core.RiskHigh || vol.DefaultSelected() {
		t.Errorf("volumes hold data: they must be high risk and never pre-selected: %+v", vol)
	}
	if bc := find(items, "build cache"); bc == nil || bc.Size != 1200000000 {
		t.Errorf("build cache = %+v", bc)
	}
}

func TestDockerScannerNotInstalledOrUnusable(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	if got := scan(t, dockerScanner{}, env); len(got) != 0 {
		t.Error("no docker, no items, no error")
	}
	env2, fr := testutil.NewEnv(t)
	fr.OnErr(dockerKey(dockerPsArgs), errors.New("permission denied while trying to connect to the Docker daemon socket"))
	_, err := dockerScanner{}.Scan(context.Background(), env2)
	if err == nil || !strings.Contains(err.Error(), "docker group") || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("an unusable docker should produce a helpful error, got %v", err)
	}
}

// --------------------------------------------------------------------- logs

func TestLogsScanner(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("journalctl --disk-usage", "Archived and active journals take up 1.2G in the file system.\n")
	logs := filepath.Join(env.Root, "var/log")
	testutil.WriteFile(t, filepath.Join(logs, "syslog"), 9000, testutil.DaysAgo(0))
	testutil.WriteFile(t, filepath.Join(logs, "syslog.1"), 4000, testutil.DaysAgo(3))
	testutil.WriteFile(t, filepath.Join(logs, "syslog.2.gz"), 1000, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(logs, "nginx/access.log.3.gz"), 500, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(logs, "journal/abc/system@1.journal"), 99999, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/crash/app.crash"), 3000, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/crash/.gitkeep"), 0, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/lib/systemd/coredump/core.x.zst"), 2000, testutil.DaysAgo(10))

	items := scan(t, logsScanner{}, env)
	assertExplained(t, items)

	j := find(items, "journal")
	if j == nil || j.Action.Op != core.OpJournalVacuumSize || j.Action.Args[0] != "200M" {
		t.Fatalf("journal item = %+v", j)
	}
	if j.Size <= 0 || j.Size >= 1200<<20 {
		t.Errorf("journal reclaimable size should be used minus the kept 200M, got %d", j.Size)
	}
	rot := find(items, "Rotated")
	if rot == nil || rot.Size != 5500 || len(rot.Action.Args) != 3 || rot.Action.Op != core.OpDeleteSystemPath {
		t.Errorf("rotated item = %+v", rot)
	}
	for _, a := range rot.Action.Args {
		if strings.HasSuffix(a, "/syslog") || strings.Contains(a, "journal") {
			t.Errorf("current logs and the journal directory must never be proposed: %s", a)
		}
	}
	crash := find(items, "Crash")
	if crash == nil || crash.Size != 5000 || len(crash.Action.Args) != 2 {
		t.Errorf("crash item = %+v", crash)
	}
}

func TestLogsScannerSmallJournalIgnored(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("journalctl --disk-usage", "Archived and active journals take up 150.0M in the file system.\n")
	if got := scan(t, logsScanner{}, env); len(got) != 0 {
		t.Errorf("a journal below the keep size should not be listed: %+v", got)
	}
}

func TestLogsBundleCapsPaths(t *testing.T) {
	var files []fileEntry
	for i := 0; i < maxPrivPaths+50; i++ {
		files = append(files, fileEntry{path: "/var/log/x." + itoa(i), size: int64(i)})
	}
	it := bundleItem("k", "Many", "logs.rotated", "/var/log", files)
	if len(it.Action.Args) != maxPrivPaths {
		t.Errorf("args = %d, want cap %d", len(it.Action.Args), maxPrivPaths)
	}
}

// ---------------------------------------------------------------- dev caches

func TestDevCacheScanner(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	testutil.WriteFile(t, filepath.Join(env.Home, ".npm/_cacache/content/a"), 3<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(env.Home, ".cache/pip/http/b"), 2<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(env.Home, "go/pkg/mod/x/y.go"), 4<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(env.Home, ".m2/repository/z.jar"), 6<<20, testutil.DaysAgo(5))
	testutil.WriteFile(t, filepath.Join(env.Home, ".cargo/registry/cache/c.crate"), 100, testutil.DaysAgo(5))

	items := scan(t, devCacheScanner{}, env)
	assertExplained(t, items)
	if len(items) != 4 {
		t.Fatalf("want npm, pip, go mod, maven (cargo is too small), got %d", len(items))
	}
	mvn := find(items, "Maven")
	if mvn == nil || mvn.Risk != core.RiskMedium || mvn.DefaultSelected() {
		t.Errorf("maven may hold locally installed artifacts: %+v", mvn)
	}
	if npm := find(items, "npm"); npm == nil || !strings.Contains(npm.Explain.Why, "tarball") {
		t.Errorf("npm explanation should be specific: %+v", npm)
	}
	names := devCacheNames()
	for _, n := range []string{"pip", "yarn", "go-build", "ms-playwright", "huggingface"} {
		if !names[n] {
			t.Errorf("%s should be claimed by devcache so usercache skips it", n)
		}
	}
}

// ----------------------------------------------------------- user-file scans

func TestProjectsScanner(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	proj := filepath.Join(env.Home, "code")
	// stale project
	testutil.WriteFile(t, filepath.Join(proj, "old/package.json"), 50, testutil.DaysAgo(400))
	testutil.WriteFile(t, filepath.Join(proj, "old/node_modules/dep/index.js"), 8000, testutil.DaysAgo(400))
	testutil.Mkdir(t, filepath.Join(proj, "old/node_modules/dep"), testutil.DaysAgo(400))
	testutil.Mkdir(t, filepath.Join(proj, "old/node_modules"), testutil.DaysAgo(400))
	// active project: package.json is recent
	testutil.WriteFile(t, filepath.Join(proj, "active/package.json"), 50, testutil.DaysAgo(2))
	testutil.WriteFile(t, filepath.Join(proj, "active/node_modules/dep/index.js"), 8000, testutil.DaysAgo(400))
	testutil.Mkdir(t, filepath.Join(proj, "active/node_modules/dep"), testutil.DaysAgo(400))
	testutil.Mkdir(t, filepath.Join(proj, "active/node_modules"), testutil.DaysAgo(400))
	// nested node_modules must not be reported separately
	testutil.WriteFile(t, filepath.Join(proj, "old/node_modules/dep/node_modules/inner/i.js"), 100, testutil.DaysAgo(400))

	items := scan(t, projectsScanner{}, env)
	assertExplained(t, items)
	if len(items) != 1 || !strings.HasSuffix(items[0].Path, "old/node_modules") {
		t.Fatalf("only the stale project should be listed once: %+v", items)
	}
	if items[0].Risk != core.RiskLow || !items[0].Action.Permanent || items[0].Size < 8000 {
		t.Errorf("item = %+v", items[0])
	}
	if !(projectsScanner{}).Info().Deep {
		t.Error("projects must be a deep scanner")
	}
}

func TestLargeScanner(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	env.Cfg.LargeSize = 1 << 20
	env.Cfg.LargeAge = 30 * 24 * 60 * 60 * 1e9
	testutil.WriteFile(t, filepath.Join(env.Home, "Downloads/ubuntu.iso"), 3<<20, testutil.DaysAgo(200))
	testutil.WriteFile(t, filepath.Join(env.Home, "Downloads/new.iso"), 3<<20, testutil.DaysAgo(2))
	testutil.WriteFile(t, filepath.Join(env.Home, "Downloads/small.txt"), 100, testutil.DaysAgo(500))
	testutil.WriteFile(t, filepath.Join(env.Home, ".cache/big"), 3<<20, testutil.DaysAgo(500))
	testutil.WriteFile(t, filepath.Join(env.Home, ".config/big"), 3<<20, testutil.DaysAgo(500))
	testutil.WriteFile(t, filepath.Join(env.Home, ".local/share/Trash/files/t"), 3<<20, testutil.DaysAgo(500))
	testutil.WriteFile(t, filepath.Join(env.Home, "keep/movie.mkv"), 4<<20, testutil.DaysAgo(500))
	env.Cfg.Exclude = []string{filepath.Join(env.Home, "keep")}

	items := scan(t, largeScanner{}, env)
	assertExplained(t, items)
	if len(items) != 1 || items[0].Title != "ubuntu.iso" {
		t.Fatalf("want only ubuntu.iso, got %+v", items)
	}
	it := items[0]
	if it.Risk != core.RiskHigh || it.DefaultSelected() || it.Action.Permanent {
		t.Errorf("large files are the user's call: high risk, not pre-selected, Trash not delete: %+v", it)
	}
}

func TestDuplicatesScanner(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	env.Cfg.DupMinSize = 1024
	same := make([]byte, 5000)
	for i := range same {
		same[i] = byte(i % 251)
	}
	sameSizeDifferent := append([]byte{}, same...)
	sameSizeDifferent[4999] ^= 0xff // differs only at the very end
	sameFirst64k := make([]byte, 200000)
	otherFirst64k := make([]byte, 200000)
	otherFirst64k[199999] = 1

	h := env.Home
	testutil.WriteContent(t, filepath.Join(h, "a/original.bin"), same, testutil.DaysAgo(100))
	testutil.WriteContent(t, filepath.Join(h, "b/copy1.bin"), same, testutil.DaysAgo(50))
	testutil.WriteContent(t, filepath.Join(h, "c/copy2.bin"), same, testutil.DaysAgo(10))
	testutil.WriteContent(t, filepath.Join(h, "d/lookalike.bin"), sameSizeDifferent, testutil.DaysAgo(10))
	testutil.WriteContent(t, filepath.Join(h, "e/big1.bin"), sameFirst64k, testutil.DaysAgo(10))
	testutil.WriteContent(t, filepath.Join(h, "e/big2.bin"), otherFirst64k, testutil.DaysAgo(10))
	testutil.WriteContent(t, filepath.Join(h, "f/tiny1"), []byte("hi"), testutil.DaysAgo(10))
	testutil.WriteContent(t, filepath.Join(h, "f/tiny2"), []byte("hi"), testutil.DaysAgo(10))
	// a hard link is the same data, not a duplicate
	if err := os.Link(filepath.Join(h, "a/original.bin"), filepath.Join(h, "a/hardlink.bin")); err != nil {
		t.Skip("hard links unsupported here")
	}

	items := scan(t, duplicatesScanner{}, env)
	assertExplained(t, items)
	if len(items) != 1 {
		t.Fatalf("exactly one duplicate set expected, got %d: %+v", len(items), items)
	}
	it := items[0]
	// original.bin and hardlink.bin are one file with two names; whichever
	// name is kept, it is the OLDEST data (not copy1/copy2).
	if !strings.HasSuffix(it.Path, "original.bin") && !strings.HasSuffix(it.Path, "hardlink.bin") {
		t.Errorf("the oldest data must be kept, keeps %s", it.Path)
	}
	removed := append([]string{it.Action.Path}, it.Action.Paths...)
	if len(removed) != 2 {
		t.Fatalf("removed = %v", removed)
	}
	for _, r := range removed {
		if !strings.HasSuffix(r, "copy1.bin") && !strings.HasSuffix(r, "copy2.bin") {
			t.Errorf("only the two real copies may be proposed for removal, got %s", r)
		}
	}
	if it.Size != 2*5000 {
		t.Errorf("reclaimable = %d, want 10000", it.Size)
	}
	if it.Risk != core.RiskMedium || it.Action.Permanent {
		t.Errorf("duplicates go to the Trash and are not auto-selected: %+v", it)
	}
	if it.Detail[0] != "Keeps: "+it.Path {
		t.Errorf("detail should say which copy is kept: %v", it.Detail)
	}
}

// -------------------------------------------------------------------- admin

func TestAdminScannerIsReportOnly(t *testing.T) {
	env, fr := testutil.NewEnv(t)
	fr.On("dpkg -S "+filepath.Join(env.Root, "opt/google"), "google-chrome-stable: /opt/google\n")
	testutil.WriteFile(t, filepath.Join(env.Root, "opt/google/chrome"), 4000, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "opt/manual-tool/bin/tool"), 6000, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/backups/dpkg.status.0"), 6<<20, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/cache/man/index"), 60<<20, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/cache/small/x"), 100, testutil.DaysAgo(10))
	testutil.WriteFile(t, filepath.Join(env.Root, "var/cache/apt/pkgcache.bin"), 80<<20, testutil.DaysAgo(10))

	items := scan(t, adminScanner{}, env)
	assertExplained(t, items)
	if len(items) != 3 {
		t.Fatalf("want manual-tool, backups and /var/cache/man, got %d: %+v", len(items), items)
	}
	for _, it := range items {
		if !it.ReportOnly() || it.DefaultSelected() {
			t.Errorf("admin items must be report-only: %+v", it)
		}
	}
	if find(items, "google") != nil {
		t.Error("package-owned /opt entries are apt's business")
	}
	if find(items, "/var/cache/apt") != nil {
		t.Error("/var/cache/apt is handled by the apt scanner")
	}
}
