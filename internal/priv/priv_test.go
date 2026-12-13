package priv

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

func newValidator(t *testing.T) (*Validator, *testutil.FakeRunner) {
	t.Helper()
	env, fr := testutil.NewEnv(t)
	return &Validator{Env: env, Guard: core.NewGuard(env.Root, env.Home)}, fr
}

func TestValidateSimpleOps(t *testing.T) {
	v, _ := newValidator(t)
	ctx := context.Background()
	p, err := v.Validate(ctx, core.OpAptAutoremove, nil)
	if err != nil || strings.Join(p.Argv, " ") != "apt-get -y autoremove" {
		t.Errorf("autoremove = %v, %v", p, err)
	}
	if p, err = v.Validate(ctx, core.OpAptClean, nil); err != nil || p.Argv[1] != "clean" {
		t.Errorf("clean = %v, %v", p, err)
	}
	if _, err = v.Validate(ctx, core.OpAptClean, []string{"--extra"}); err == nil {
		t.Error("apt-clean must reject arguments")
	}
	if _, err = v.Validate(ctx, core.OpAptAutoremove, []string{"x"}); err == nil {
		t.Error("autoremove must reject arguments")
	}
	if _, err = v.Validate(ctx, "rm-rf", nil); err == nil {
		t.Error("unknown ops must be refused")
	}
}

func TestValidateJournalVacuum(t *testing.T) {
	v, _ := newValidator(t)
	p, err := v.Validate(context.Background(), core.OpJournalVacuumSize, []string{"200M"})
	if err != nil || p.Argv[1] != "--vacuum-size=200M" {
		t.Errorf("vacuum = %v, %v", p, err)
	}
	for _, bad := range [][]string{nil, {"200"}, {"1T"}, {"200M", "x"}, {"--vacuum-time=0"}, {"$(id)"}} {
		if _, err := v.Validate(context.Background(), core.OpJournalVacuumSize, bad); err == nil {
			t.Errorf("vacuum args %v should be refused", bad)
		}
	}
}

func TestValidatePackageNamesAreSanitised(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W -f=${db:Status-Abbrev} oldpkg", "rc \n")
	fr.On("dpkg-query -W -f=${db:Status-Abbrev} installed", "ii \n")
	ctx := context.Background()

	p, err := v.Validate(ctx, core.OpDpkgPurgeRC, []string{"oldpkg"})
	if err != nil || strings.Join(p.Argv, " ") != "dpkg --purge oldpkg" {
		t.Errorf("purge rc = %v, %v", p, err)
	}
	if _, err = v.Validate(ctx, core.OpDpkgPurgeRC, []string{"installed"}); err == nil {
		t.Error("an installed package must never be purged through the rc operation")
	}
	for _, evil := range []string{"-rf", "--force-all", "a;b", "a b", "$(id)", "../x", "", "UPPER"} {
		if _, err := v.Validate(ctx, core.OpDpkgPurgeRC, []string{evil}); err == nil {
			t.Errorf("package name %q must be refused", evil)
		}
	}
	if _, err = v.Validate(ctx, core.OpDpkgPurgeRC, nil); err == nil {
		t.Error("purge with no packages must be refused")
	}
}

func TestValidateKernelRemoveProtectsRunningKernel(t *testing.T) {
	v, _ := newValidator(t) // running kernel is 6.8.0-45-generic
	ctx := context.Background()
	for _, running := range []string{
		"linux-image-6.8.0-45-generic", "linux-headers-6.8.0-45", "linux-modules-6.8.0-45-generic",
	} {
		if _, err := v.Validate(ctx, core.OpKernelRemove, []string{running}); err == nil || !strings.Contains(err.Error(), "running kernel") {
			t.Errorf("removing %s must be refused as the running kernel, got %v", running, err)
		}
	}
	// a mixed list is refused entirely
	if _, err := v.Validate(ctx, core.OpKernelRemove, []string{"linux-image-6.8.0-40-generic", "linux-image-6.8.0-45-generic"}); err == nil {
		t.Error("a list containing the running kernel must be refused as a whole")
	}
	p, err := v.Validate(ctx, core.OpKernelRemove, []string{"linux-image-6.8.0-40-generic", "linux-headers-6.8.0-40"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Argv[0] != "apt-get" || p.Argv[2] != "purge" {
		t.Errorf("argv = %v", p.Argv)
	}
	for _, notKernel := range []string{"bash", "linux-image-generic", "libc6"} {
		if _, err := v.Validate(ctx, core.OpKernelRemove, []string{notKernel}); err == nil {
			t.Errorf("%s is not a versioned kernel package and must be refused", notKernel)
		}
	}
	v.Env.Kernel = ""
	if _, err := v.Validate(ctx, core.OpKernelRemove, []string{"linux-image-6.8.0-40-generic"}); err == nil {
		t.Error("with an unknown running kernel nothing may be removed")
	}
}

const snapOut = `Name    Version  Rev   Tracking       Publisher  Notes
core22  20240111 1380  latest/stable  canonical  base
core22  20231123 1033  latest/stable  canonical  base,disabled
firefox 125.0    3836  latest/stable  mozilla    -
firefox 124.0    3779  latest/stable  mozilla    disabled
`

func TestValidateSnapRemoveOnlyDisabled(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("snap list --all", snapOut)
	ctx := context.Background()
	p, err := v.Validate(ctx, core.OpSnapRemoveRev, []string{"firefox", "3779"})
	if err != nil || strings.Join(p.Argv, " ") != "snap remove firefox --revision=3779" {
		t.Errorf("snap remove = %v, %v", p, err)
	}
	if _, err = v.Validate(ctx, core.OpSnapRemoveRev, []string{"firefox", "3836"}); err == nil {
		t.Error("the active revision must never be removed")
	}
	if _, err = v.Validate(ctx, core.OpSnapRemoveRev, []string{"core22", "1380"}); err == nil {
		t.Error("an enabled base snap must never be removed")
	}
	if _, err = v.Validate(ctx, core.OpSnapRemoveRev, []string{"core22", "1033"}); err != nil {
		t.Errorf("disabled revision with notes 'base,disabled' should be allowed: %v", err)
	}
	for _, bad := range [][]string{{"firefox"}, {"--purge", "1"}, {"firefox", "12x"}, {"firefox", "../1"}} {
		if _, err := v.Validate(ctx, core.OpSnapRemoveRev, bad); err == nil {
			t.Errorf("snap args %v must be refused", bad)
		}
	}
}

func TestValidateDeleteSystemPath(t *testing.T) {
	v, _ := newValidator(t)
	root := v.Env.Root
	ok := []string{
		filepath.Join(root, "var/log/syslog.1"),
		filepath.Join(root, "var/log/nginx/access.log.2.gz"),
		filepath.Join(root, "var/crash/_usr_bin_app.1000.crash"),
		filepath.Join(root, "var/lib/systemd/coredump/core.app.zst"),
		filepath.Join(root, "var/lib/snapd/cache/abcdef"),
	}
	for _, p := range ok {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := v.Validate(context.Background(), core.OpDeleteSystemPath, []string{p}); err != nil {
			t.Errorf("%s should be allowed: %v", p, err)
		}
	}
	bad := []string{
		filepath.Join(root, "var/log/syslog"),      // current log, not rotated
		filepath.Join(root, "var/log/auth.log"),    // current log
		filepath.Join(root, "etc/passwd"),          // protected
		filepath.Join(root, "usr/bin/ls"),          // protected
		filepath.Join(root, "var/lib/dpkg/status"), // protected
		filepath.Join(root, "home/tester/file"),    // user data is not the helper's business
		filepath.Join(root, "var/log"),             // the directory itself
		"relative/path",
	}
	for _, p := range bad {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, "etc")), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := v.Validate(context.Background(), core.OpDeleteSystemPath, []string{p}); err == nil {
			t.Errorf("%s must be refused", p)
		}
	}
	if _, err := v.Validate(context.Background(), core.OpDeleteSystemPath, append([]string{ok[0]}, bad[0])); err == nil {
		t.Error("one bad path must refuse the whole request")
	}
	if _, err := v.Validate(context.Background(), core.OpDeleteSystemPath, nil); err == nil {
		t.Error("no paths must be refused")
	}
}

func TestValidateRejectsHugeRequests(t *testing.T) {
	v, _ := newValidator(t)
	args := make([]string, maxArgs+1)
	for i := range args {
		args[i] = "x"
	}
	if _, err := v.Validate(context.Background(), core.OpDpkgPurgeRC, args); err == nil {
		t.Error("too many arguments must be refused")
	}
}

func TestExecuteDeletesValidatedPaths(t *testing.T) {
	v, _ := newValidator(t)
	f := filepath.Join(v.Env.Root, "var/crash/a.crash")
	testutil.WriteFile(t, f, 10, testutil.DaysAgo(40))
	plan, err := v.Validate(context.Background(), core.OpDeleteSystemPath, []string{f})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Execute(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Error("crash report should have been deleted")
	}
}

func TestRunHelperRequiresRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	v, _ := newValidator(t)
	err := RunHelper(context.Background(), v, core.OpAptClean, nil)
	if err == nil || !strings.Contains(err.Error(), "root") {
		t.Errorf("helper must refuse to run unprivileged, got %v", err)
	}
}

func TestClientDirectWhenRootAndPkexecOtherwise(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W -f=${db:Status-Abbrev} oldpkg", "rc ")

	var execName string
	var execArgs []string
	c := &Client{
		V: v, Self: "/usr/bin/winnow",
		IsRoot: func() bool { return false }, Trusted: func(string) error { return nil },
		Exec: func(_ context.Context, name string, args ...string) error {
			execName, execArgs = name, args
			return nil
		},
	}
	if err := c.Do(context.Background(), core.OpDpkgPurgeRC, []string{"oldpkg"}); err != nil {
		t.Fatal(err)
	}
	if execName != "pkexec" || strings.Join(execArgs, " ") != "/usr/bin/winnow helper dpkg-purge-rc oldpkg" {
		t.Errorf("pkexec invocation = %s %v", execName, execArgs)
	}

	// An invalid request is refused locally and never reaches pkexec.
	execName = ""
	if err := c.Do(context.Background(), core.OpDpkgPurgeRC, []string{"-rf"}); err == nil {
		t.Error("invalid args must be refused")
	}
	if execName != "" {
		t.Error("pkexec must not be called for a refused request")
	}

	// pkexec failure (for example the user pressed Cancel) is reported.
	c.Exec = func(context.Context, string, ...string) error { return errors.New("exit status 126") }
	err := c.Do(context.Background(), core.OpDpkgPurgeRC, []string{"oldpkg"})
	if err == nil || !strings.Contains(err.Error(), "did not complete") {
		t.Errorf("pkexec failure = %v", err)
	}

	if err := c.Check(context.Background(), core.OpAptClean, nil); err != nil {
		t.Errorf("Check = %v", err)
	}
	if err := c.Check(context.Background(), "nope", nil); err == nil {
		t.Error("Check must reject unknown operations")
	}
}
