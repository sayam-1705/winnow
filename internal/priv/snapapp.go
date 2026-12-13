package priv

import (
	"context"
	"errors"
	"fmt"

	"github.com/sayam-1705/winnow/internal/core"
)

// validateSnapRemoveApp approves removing one whole snap application. It must
// be an installed, current snap that is not a base, runtime, kernel or snapd.
// snap itself refuses to remove a snap that another one still needs, and by
// default it saves a snapshot of the app's data first.
func (v *Validator) validateSnapRemoveApp(ctx context.Context, args []string) (*Plan, error) {
	if len(args) != 1 || !snapRe.MatchString(args[0]) {
		return nil, errors.New("snap-remove-app needs exactly one valid snap name")
	}
	out, err := v.Env.Run.Run(ctx, "snap", "list")
	if err != nil {
		return nil, fmt.Errorf("cannot list snaps: %w", err)
	}
	for _, a := range core.ParseSnapApps(string(out)) {
		if a.Name != args[0] {
			continue
		}
		if reason := core.SnapProtectedReason(a.Name, a.Notes); reason != "" {
			return nil, fmt.Errorf("refusing to remove %s: %s", a.Name, reason)
		}
		return &Plan{Argv: []string{"snap", "remove", a.Name}}, nil
	}
	return nil, fmt.Errorf("%s is not an installed snap", args[0])
}
