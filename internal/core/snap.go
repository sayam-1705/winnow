package core

import "strings"

// SnapApp is one row of `snap list`.
type SnapApp struct {
	Name, Version, Rev, Publisher, Notes string
}

// ParseSnapApps parses `snap list` (or `snap list --all`; disabled old
// revisions are skipped).
func ParseSnapApps(out string) []SnapApp {
	var apps []SnapApp
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] == "Name" {
			continue
		}
		notes := f[len(f)-1]
		if strings.Contains(notes, "disabled") {
			continue
		}
		apps = append(apps, SnapApp{Name: f[0], Version: f[1], Rev: f[2], Publisher: f[len(f)-2], Notes: notes})
	}
	return apps
}

var snapProtectedPrefixes = []string{"core", "bare", "snapd", "gnome-", "gtk-", "mesa-", "kf5-", "kde-", "ubuntu-"}

// SnapProtectedReason returns why a snap must never be removed from the app
// list: runtimes, bases, snapd itself and system components other snaps need.
func SnapProtectedReason(name, notes string) string {
	for _, n := range []string{"base", "snapd", "kernel", "gadget"} {
		if strings.Contains(notes, n) {
			return "a " + n + " snap that the system or other snaps depend on"
		}
	}
	for _, p := range snapProtectedPrefixes {
		if strings.HasPrefix(name, p) {
			return "a runtime or system snap that other snaps depend on"
		}
	}
	return ""
}
