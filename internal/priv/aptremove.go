package priv

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
)

var remvRe = regexp.MustCompile(`^Remv\s+(\S+)`)

// validateAptRemove approves removing packages the user picked from the
// package list. Removing a package can silently take others with it, so the
// request is only accepted if:
//
//   - every requested package is installed and not protected (Essential,
//     priority required/important, or a core system component), and
//   - a simulation (`apt-get -s remove`) shows that nothing protected, and
//     no part of the running kernel, would be removed as a side effect.
//
// Packages that would be removed along with the requested ones are returned
// in the plan's note so the preview can show them.
func (v *Validator) validateAptRemove(ctx context.Context, args []string) (*Plan, error) {
	return v.validateAptChange(ctx, args, false)
}

// validateAptUninstall is the application variant: it also removes the
// dependencies that were installed only for these packages (apt's
// --auto-remove), so uninstalling a vendor's metapackage such as mongodb-org
// takes its server and tools with it. The simulation lists everything that
// would go, and the same protections apply to every one of those packages.
func (v *Validator) validateAptUninstall(ctx context.Context, args []string) (*Plan, error) {
	return v.validateAptChange(ctx, args, true)
}

func (v *Validator) validateAptChange(ctx context.Context, args []string, autoRemove bool) (*Plan, error) {
	if err := requirePackages(args); err != nil {
		return nil, err
	}
	out, err := v.Env.Run.Run(ctx, "dpkg-query", "-W", core.DpkgFullFormat)
	if err != nil {
		return nil, fmt.Errorf("cannot read the package database: %w", err)
	}
	info := map[string]core.DpkgPackage{}
	for _, p := range core.ParseDpkgFull(string(out)) {
		info[p.Name] = p
	}

	asked := map[string]bool{}
	for _, name := range args {
		p, ok := info[name]
		if !ok || p.Status != "ii" {
			return nil, fmt.Errorf("%s is not an installed package", name)
		}
		if reason := core.ProtectedReason(name, p.Essential, p.Priority); reason != "" {
			return nil, fmt.Errorf("refusing to remove %s: %s", name, reason)
		}
		asked[name] = true
	}

	flags := []string{"remove"}
	if autoRemove {
		flags = append(flags, "--auto-remove")
	}
	sim, err := v.Env.Run.Run(ctx, "apt-get", append(append([]string{"-s"}, flags...), args...)...)
	if err != nil {
		return nil, fmt.Errorf("apt cannot remove %s: %w", strings.Join(args, ", "), err)
	}
	running := core.KernelBaseVersion(v.Env.Kernel)
	var also []string
	for _, line := range strings.Split(string(sim), "\n") {
		m := remvRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name, _, _ := strings.Cut(m[1], ":") // drop an :arch suffix
		if asked[name] {
			continue
		}
		p := info[name]
		if reason := core.ProtectedReason(name, p.Essential, p.Priority); reason != "" {
			return nil, fmt.Errorf("refusing: removing %s would also remove %s, which is %s",
				strings.Join(args, ", "), name, reason)
		}
		if ver, _, ok := core.ParseKernelPackage(name); ok && running != "" && ver == running {
			return nil, fmt.Errorf("refusing: removing %s would also remove %s, part of the running kernel",
				strings.Join(args, ", "), name)
		}
		also = append(also, name)
	}

	plan := &Plan{
		Argv: append(append([]string{"apt-get", "-y"}, flags...), args...),
		Env:  []string{"DEBIAN_FRONTEND=noninteractive"},
	}
	if len(also) > 0 {
		// The "This also removes" wording is what the CLI and GUI look for
		// to show the warning before anything is confirmed.
		plan.Note = fmt.Sprintf("%s %d dependent package(s): %s.", core.AlsoRemovedMarker, len(also), strings.Join(also, ", "))
	}
	return plan, nil
}
