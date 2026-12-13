// Package priv implements Winnow's privileged helper. Root-only work is never
// done by running the whole application as root. Instead the unprivileged
// program asks pkexec to run `winnow helper <op> <args...>`, and the helper
// re-validates the operation against a fixed allow-list before doing
// anything. The helper trusts nothing the caller says.
package priv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
)

var (
	pkgRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,100}(:[a-z0-9-]{1,20})?$`)
	snapRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	revRe     = regexp.MustCompile(`^[0-9]{1,8}$`)
	vacuumRe  = regexp.MustCompile(`^[0-9]{1,6}[KMG]$`)
	rotatedRe = core.RotatedLogRe
)

const maxArgs = 500

// Plan is a validated operation ready to execute.
type Plan struct {
	Argv        []string // command to run (empty for pure deletions)
	Env         []string // extra environment variables
	DeletePaths []string // paths to remove through the Guard
	Note        string   // side effects worth showing in a preview
}

// Validator checks privileged operations.
type Validator struct {
	Env   *core.Env
	Guard *core.Guard
}

// Validate turns (op, args) into a Plan or explains why it is refused.
func (v *Validator) Validate(ctx context.Context, op string, args []string) (*Plan, error) {
	if len(args) > maxArgs {
		return nil, fmt.Errorf("too many arguments (%d)", len(args))
	}
	noninteractive := []string{"DEBIAN_FRONTEND=noninteractive"}
	switch op {
	case core.OpAptAutoremove:
		if len(args) != 0 {
			return nil, errors.New("apt-autoremove takes no arguments")
		}
		return &Plan{Argv: []string{"apt-get", "-y", "autoremove"}, Env: noninteractive}, nil

	case core.OpAptClean:
		if len(args) != 0 {
			return nil, errors.New("apt-clean takes no arguments")
		}
		return &Plan{Argv: []string{"apt-get", "clean"}}, nil

	case core.OpDpkgPurgeRC:
		if err := requirePackages(args); err != nil {
			return nil, err
		}
		for _, p := range args {
			out, err := v.Env.Run.Run(ctx, "dpkg-query", "-W", "-f=${db:Status-Abbrev}", p)
			if err != nil {
				return nil, fmt.Errorf("cannot check state of %s: %w", p, err)
			}
			if strings.TrimSpace(string(out)) != "rc" {
				return nil, fmt.Errorf("%s is not in the removed-but-configured (rc) state", p)
			}
		}
		return &Plan{Argv: append([]string{"dpkg", "--purge"}, args...)}, nil

	case core.OpKernelRemove:
		if err := requirePackages(args); err != nil {
			return nil, err
		}
		running := core.KernelBaseVersion(v.Env.Kernel)
		if running == "" {
			return nil, errors.New("cannot determine the running kernel; refusing to remove kernels")
		}
		for _, p := range args {
			ver, _, ok := core.ParseKernelPackage(p)
			if !ok {
				return nil, fmt.Errorf("%s is not a versioned kernel package", p)
			}
			if ver == running || strings.Contains(p, v.Env.Kernel) {
				return nil, fmt.Errorf("refusing to remove %s: it belongs to the running kernel", p)
			}
		}
		return &Plan{Argv: append([]string{"apt-get", "-y", "purge"}, args...), Env: noninteractive}, nil

	case core.OpJournalVacuumSize:
		if len(args) != 1 || !vacuumRe.MatchString(args[0]) {
			return nil, errors.New("journal-vacuum-size needs one size such as 200M")
		}
		return &Plan{Argv: []string{"journalctl", "--vacuum-size=" + args[0]}}, nil

	case core.OpSnapRemoveRev:
		if len(args) != 2 || !snapRe.MatchString(args[0]) || !revRe.MatchString(args[1]) {
			return nil, errors.New("snap-remove-rev needs a snap name and a revision number")
		}
		out, err := v.Env.Run.Run(ctx, "snap", "list", "--all")
		if err != nil {
			return nil, fmt.Errorf("cannot list snaps: %w", err)
		}
		if !snapRevisionDisabled(string(out), args[0], args[1]) {
			return nil, fmt.Errorf("%s revision %s is not a disabled old revision", args[0], args[1])
		}
		return &Plan{Argv: []string{"snap", "remove", args[0], "--revision=" + args[1]}}, nil

	case core.OpAptRemove:
		return v.validateAptRemove(ctx, args)

	case core.OpAptUninstall:
		return v.validateAptUninstall(ctx, args)

	case core.OpSnapRemoveApp:
		return v.validateSnapRemoveApp(ctx, args)

	case core.OpDeleteSystemPath:
		if len(args) == 0 {
			return nil, errors.New("delete-system-path needs at least one path")
		}
		for _, p := range args {
			if err := v.checkSystemPath(p); err != nil {
				return nil, err
			}
		}
		return &Plan{DeletePaths: args}, nil
	}
	return nil, fmt.Errorf("unknown privileged operation %q", op)
}

func requirePackages(args []string) error {
	if len(args) == 0 {
		return errors.New("at least one package name is required")
	}
	for _, a := range args {
		if !pkgRe.MatchString(a) {
			return fmt.Errorf("invalid package name %q", a)
		}
	}
	return nil
}

func snapRevisionDisabled(listOutput, name, rev string) bool {
	for _, line := range strings.Split(listOutput, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] != name || f[2] != rev {
			continue
		}
		return strings.Contains(f[len(f)-1], "disabled")
	}
	return false
}

// checkSystemPath allows deleting only specific kinds of system files.
func (v *Validator) checkSystemPath(p string) error {
	if err := v.Guard.Check(p); err != nil {
		return err
	}
	root := v.Env.Root
	under := func(dir string) bool {
		d := filepath.Join(root, dir) + string(filepath.Separator)
		return strings.HasPrefix(p, d)
	}
	switch {
	case under("/var/crash"), under("/var/lib/systemd/coredump"),
		under("/var/tmp"), under("/tmp"), under("/var/lib/snapd/cache"):
		return nil
	case under("/var/log"):
		if rotatedRe.MatchString(filepath.Base(p)) {
			return nil
		}
		return fmt.Errorf("%s is not a rotated log file", p)
	}
	return fmt.Errorf("%s is not a location the helper may clean", p)
}

// Execute runs a validated Plan.
func (v *Validator) Execute(ctx context.Context, p *Plan) error {
	for _, path := range p.DeletePaths {
		if _, err := v.Guard.Remove(ctx, path, core.RemoveOptions{}); err != nil {
			return err
		}
	}
	if len(p.Argv) == 0 {
		return nil
	}
	tool, err := resolveTool(p.Argv[0])
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, tool, p.Argv[1:]...)
	cmd.Env = cleanEnv(p.Env)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if hint := explainPackageFailure(string(out)); hint != "" {
			return fmt.Errorf("%s: %s", p.Argv[0], hint)
		}
		return fmt.Errorf("%s failed: %w: %s", p.Argv[0], err, strings.TrimSpace(tail(string(out), 600)))
	}
	return nil
}

// explainPackageFailure turns the two most common apt/dpkg failures into
// advice a person can act on. It returns "" for anything else.
func explainPackageFailure(output string) string {
	switch {
	case strings.Contains(output, "Could not get lock"),
		strings.Contains(output, "Unable to acquire the dpkg frontend lock"),
		strings.Contains(output, "is another process using it"),
		strings.Contains(output, "Waiting for cache lock"):
		return "another package manager is running (Software Updater, apt, or dpkg). " +
			"Wait for it to finish, then try again. Nothing was changed."
	case strings.Contains(output, "dpkg was interrupted"):
		return "a previous package operation was interrupted. Run 'sudo dpkg --configure -a' " +
			"in a terminal, then try again."
	}
	return ""
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}

// RunHelper is the body of `winnow helper`: it must run as root.
func RunHelper(ctx context.Context, v *Validator, op string, args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("the helper must run as root (it is normally started through pkexec)")
	}
	// Whatever PATH the caller had, validation and execution use system tools only.
	_ = os.Setenv("PATH", safePath)
	plan, err := v.Validate(ctx, op, args)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	return v.Execute(ctx, plan)
}

// Client implements core.PrivRunner. When already root it runs operations
// directly; otherwise it asks pkexec to start the helper.
type Client struct {
	V    *Validator
	Self string // path of the winnow binary
	// Exec runs a command; tests replace it.
	Exec func(ctx context.Context, name string, args ...string) error
	// IsRoot reports whether the process is root; tests replace it.
	IsRoot func() bool
	// Trusted decides whether Self may be started as root through pkexec;
	// nil means TrustedBinary. Tests replace it.
	Trusted func(path string) error
}

// NewClient builds a Client for the running binary.
func NewClient(env *core.Env, guard *core.Guard) *Client {
	self, err := os.Executable()
	if err != nil {
		self = "winnow"
	}
	return &Client{
		V:      &Validator{Env: env, Guard: guard},
		Self:   self,
		IsRoot: func() bool { return os.Geteuid() == 0 },
		Exec: func(ctx context.Context, name string, args ...string) error {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
			return cmd.Run()
		},
	}
}

// Check validates an operation without running it (used by dry runs).
func (c *Client) Check(ctx context.Context, op string, args []string) error {
	_, err := c.V.Validate(ctx, op, args)
	return err
}

// Preview validates an operation and returns a note about its side effects
// (used by dry runs and the GUI preview).
func (c *Client) Preview(ctx context.Context, op string, args []string) (string, error) {
	plan, err := c.V.Validate(ctx, op, args)
	if err != nil {
		return "", err
	}
	return plan.Note, nil
}

// Do validates locally, then executes directly (as root) or through pkexec.
func (c *Client) Do(ctx context.Context, op string, args []string) error {
	plan, err := c.V.Validate(ctx, op, args)
	if err != nil {
		return err
	}
	if c.IsRoot() {
		return c.V.Execute(ctx, plan)
	}
	trusted := c.Trusted
	if trusted == nil {
		trusted = TrustedBinary
	}
	if err := trusted(c.Self); err != nil {
		return fmt.Errorf("refusing to ask for administrator rights from %s: %w. "+
			"Install Winnow from the .deb package (or with 'make install') so it lives in a root-owned folder, "+
			"or run it with sudo", c.Self, err)
	}
	argv := append([]string{c.Self, "helper", op}, args...)
	if err := c.Exec(ctx, "pkexec", argv...); err != nil {
		return fmt.Errorf("privileged step %q did not complete: %w", op, err)
	}
	return nil
}
