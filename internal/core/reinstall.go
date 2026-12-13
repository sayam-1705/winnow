package core

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// AlsoRemovedMarker starts the sentence the privileged helper uses to list
// the packages a removal takes with it ("This also removes 2 dependent
// package(s): a, b."). The CLI, GUI and action log all read it back.
const AlsoRemovedMarker = "This also removes"

// AlsoRemoved extracts the package names from such a note.
func AlsoRemoved(note string) []string {
	_, rest, ok := strings.Cut(note, AlsoRemovedMarker)
	if !ok {
		return nil
	}
	_, list, ok := strings.Cut(rest, "): ")
	if !ok {
		return nil
	}
	list = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(list), "."))
	var names []string
	for _, n := range strings.Split(list, ", ") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return names
}

// safeToken is what a package, snap or Flatpak name may look like in a
// command that Winnow prints for the user to run.
var safeToken = regexp.MustCompile(`^[A-Za-z0-9@][A-Za-z0-9@._/+:-]*$`)

func allSafe(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, t := range tokens {
		if !safeToken.MatchString(t) {
			return false
		}
	}
	return true
}

// ReinstallCommand returns a command that puts back what a successful action
// removed, or "" when there is none (deleted caches come back by themselves;
// Docker and journal cleanups cannot be restored). The command is rebuilt from
// the structured action and every name is checked, so a damaged or tampered
// log can never make Winnow print anything but a plain install command.
func ReinstallCommand(a Action, also []string) string {
	switch a.Kind {
	case ActionPrivOp:
		switch a.Op {
		case OpAptRemove, OpAptUninstall, OpKernelRemove:
			pkgs := dedupe(append(append([]string{}, a.Args...), also...))
			if allSafe(pkgs) {
				return "sudo apt install " + strings.Join(pkgs, " ")
			}
		case OpSnapRemoveApp:
			if allSafe(a.Args) && len(a.Args) == 1 {
				return "sudo snap install " + a.Args[0]
			}
		}
	case ActionCommand:
		c := a.Cmd
		switch {
		case len(c) == 4 && c[0] == "npm" && c[1] == "uninstall" && c[2] == "-g" && allSafe(c[3:]):
			return "npm install -g " + c[3]
		case len(c) == 4 && c[0] == "pnpm" && c[1] == "remove" && c[2] == "-g" && allSafe(c[3:]):
			return "pnpm add -g " + c[3]
		case len(c) == 7 && c[0] == "python3" && c[1] == "-m" && c[2] == "pip" && c[3] == "uninstall" &&
			c[4] == "-y" && c[5] == "--break-system-packages" && allSafe(c[6:]):
			return "python3 -m pip install --user --break-system-packages " + c[6]
		case len(c) == 4 && c[0] == "flatpak" && c[1] == "uninstall" && c[2] == "-y" && allSafe(c[3:]):
			return "flatpak install " + c[3]
		}
	}
	return ""
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ReinstallPlan turns log entries into the shortest list of commands that
// restores what Winnow removed: all APT packages are merged into one
// `apt install`, everything else keeps one line each. Only successful
// removals at or after since count (a zero since means all of them).
func ReinstallPlan(entries []LogEntry, since time.Time) []string {
	var apt []string
	var others []string
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Status != StatusOK || e.Time.Before(since) {
			continue
		}
		cmd := ReinstallCommand(e.Action, e.AlsoRemoved)
		switch {
		case cmd == "":
		case strings.HasPrefix(cmd, "sudo apt install "):
			apt = append(apt, strings.Fields(strings.TrimPrefix(cmd, "sudo apt install "))...)
		case !seen[cmd]:
			seen[cmd] = true
			others = append(others, cmd)
		}
	}
	var plan []string
	if apt = dedupe(apt); len(apt) > 0 {
		sort.Strings(apt)
		plan = append(plan, "sudo apt install "+strings.Join(apt, " "))
	}
	return append(plan, others...)
}
