package priv

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/testutil"
)

// generousRunner answers every query the validators make in a way that lets
// them get as deep as possible: every requested name is an installed
// package, `rc`, a disabled snap and removable by apt. If the validator still
// refuses, that is its own logic; if it accepts, the invariants below must hold.
type generousRunner struct{ names []string }

func (g generousRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	key := name + " " + strings.Join(args, " ")
	switch {
	case name == "dpkg-query" && len(args) >= 2 && args[0] == "-W" && strings.HasPrefix(args[1], "-f=${db:Status-Abbrev}|"):
		var b strings.Builder
		for _, n := range g.names {
			fmt.Fprintf(&b, "ii |%s|1.0|10|no|optional|fuzz\n", n)
		}
		return []byte(b.String()), nil
	case name == "dpkg-query":
		return []byte("rc "), nil
	case name == "apt-get":
		var b strings.Builder
		for _, n := range g.names {
			fmt.Fprintf(&b, "Remv %s [1.0]\n", n)
		}
		return []byte(b.String()), nil
	case name == "snap":
		var b strings.Builder
		b.WriteString("Name Version Rev Tracking Publisher Notes\n")
		for _, n := range g.names {
			fmt.Fprintf(&b, "%s 1.0 12 latest/stable x disabled\n%s 1.0 13 latest/stable x -\n", n, n)
		}
		return []byte(b.String()), nil
	}
	return nil, fmt.Errorf("unexpected command %s", key)
}

func (generousRunner) Has(string) bool { return true }

var (
	safeArg  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:/=-]*$`)
	allowedC = map[string]bool{"apt-get": true, "dpkg": true, "snap": true, "journalctl": true}
)

func FuzzValidate(f *testing.F) {
	for _, op := range []string{core.OpAptAutoremove, core.OpAptClean, core.OpDpkgPurgeRC, core.OpKernelRemove,
		core.OpJournalVacuumSize, core.OpSnapRemoveRev, core.OpDeleteSystemPath, core.OpAptRemove,
		core.OpAptUninstall, core.OpSnapRemoveApp, "bogus", ""} {
		f.Add(op, "htop\x00vlc")
		f.Add(op, "-rf\x00/")
		f.Add(op, "linux-image-6.8.0-40-generic")
		f.Add(op, "200M")
		f.Add(op, "/var/log/syslog.1.gz\x00/etc/passwd")
		f.Add(op, "firefox\x0012")
	}
	f.Fuzz(func(t *testing.T, op, joined string) {
		args := strings.Split(joined, "\x00")
		if joined == "" {
			args = nil
		}
		env, _ := testutil.NewEnv(t)
		env.Run = generousRunner{names: args}
		v := &Validator{Env: env, Guard: core.NewGuard(env.Root, env.Home)}
		plan, err := v.Validate(context.Background(), op, args)
		if err != nil {
			return
		}
		if plan == nil {
			t.Fatalf("%s %q: nil plan without an error", op, args)
		}
		if len(plan.Argv) > 0 {
			if !allowedC[plan.Argv[0]] {
				t.Fatalf("%s: plan runs %q, which is not an allowed tool", op, plan.Argv[0])
			}
			for _, a := range plan.Argv[1:] {
				if strings.HasPrefix(a, "-") {
					// only the fixed flags the validators add themselves
					switch a {
					case "-y", "-s", "--auto-remove", "--purge", "--revision=", "--vacuum-size=":
						continue
					}
					if strings.HasPrefix(a, "--revision=") || strings.HasPrefix(a, "--vacuum-size=") {
						continue
					}
					t.Fatalf("%s %q: argument %q looks like an option injected from user input (argv %v)", op, args, a, plan.Argv)
				}
				if !safeArg.MatchString(a) {
					t.Fatalf("%s %q: argument %q has unexpected characters (argv %v)", op, args, a, plan.Argv)
				}
			}
		}
		for _, p := range plan.DeletePaths {
			if !strings.HasPrefix(p, env.Root) {
				t.Fatalf("%s: delete path %q is outside the root", op, p)
			}
			if err := v.Guard.Check(p); err != nil {
				t.Fatalf("%s: delete path %q does not pass the Guard: %v", op, p, err)
			}
		}
	})
}
