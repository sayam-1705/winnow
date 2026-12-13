package core_test

import (
	"strings"
	"testing"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
)

func TestAlsoRemovedRoundTrip(t *testing.T) {
	note := core.AlsoRemovedMarker + " 2 dependent package(s): libvlc5, vlc-data."
	got := core.AlsoRemoved("would as root: apt-uninstall vlc. " + note)
	if strings.Join(got, ",") != "libvlc5,vlc-data" {
		t.Errorf("got %v", got)
	}
	for _, bad := range []string{"", "nothing here", core.AlsoRemovedMarker, core.AlsoRemovedMarker + " 1 dependent package(s): ."} {
		if got := core.AlsoRemoved(bad); len(got) != 0 {
			t.Errorf("AlsoRemoved(%q) = %v", bad, got)
		}
	}
}

func TestReinstallCommand(t *testing.T) {
	priv := func(op string, args ...string) core.Action {
		return core.Action{Kind: core.ActionPrivOp, Op: op, Args: args}
	}
	cmd := func(c ...string) core.Action { return core.Action{Kind: core.ActionCommand, Cmd: c} }
	for _, c := range []struct {
		name string
		a    core.Action
		also []string
		want string
	}{
		{"apt remove", priv(core.OpAptRemove, "htop"), nil, "sudo apt install htop"},
		{"apt uninstall with dependents", priv(core.OpAptUninstall, "vlc"), []string{"libvlc5", "vlc"}, "sudo apt install vlc libvlc5"},
		{"kernel", priv(core.OpKernelRemove, "linux-image-6.8.0-40-generic"), nil, "sudo apt install linux-image-6.8.0-40-generic"},
		{"snap", priv(core.OpSnapRemoveApp, "firefox"), nil, "sudo snap install firefox"},
		{"npm", cmd("npm", "uninstall", "-g", "@angular/cli"), nil, "npm install -g @angular/cli"},
		{"pnpm", cmd("pnpm", "remove", "-g", "eslint"), nil, "pnpm add -g eslint"},
		{"pip", cmd("python3", "-m", "pip", "uninstall", "-y", "--break-system-packages", "requests"), nil,
			"python3 -m pip install --user --break-system-packages requests"},
		{"flatpak", cmd("flatpak", "uninstall", "-y", "org.gimp.GIMP"), nil, "flatpak install org.gimp.GIMP"},
		// nothing to restore
		{"cache delete", core.Action{Kind: core.ActionDeletePath, Path: "/x"}, nil, ""},
		{"autoremove", priv(core.OpAptAutoremove), nil, ""},
		{"docker", cmd("docker", "rm", "abc"), nil, ""},
		// anything that is not a plain name is refused, whatever the log says
		{"injected apt arg", priv(core.OpAptRemove, "htop; rm -rf ~"), nil, ""},
		{"option as package", priv(core.OpAptRemove, "-oAPT::Update"), nil, ""},
		{"injected dependent", priv(core.OpAptRemove, "htop"), []string{"x$(id)"}, ""},
		{"wrong shape npm", cmd("npm", "uninstall", "-g", "a", "b"), nil, ""},
		{"npm injected", cmd("npm", "uninstall", "-g", "a;b"), nil, ""},
		{"pip other flags", cmd("python3", "-m", "pip", "uninstall", "-y", "--break-system-packages", "--target=/x", "p"), nil, ""},
	} {
		if got := core.ReinstallCommand(c.a, c.also); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestReinstallPlan(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	apt := func(days int, st core.Status, also []string, pkgs ...string) core.LogEntry {
		return core.LogEntry{Time: now.AddDate(0, 0, -days), Status: st, AlsoRemoved: also,
			Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptUninstall, Args: pkgs}}
	}
	entries := []core.LogEntry{
		apt(40, core.StatusOK, nil, "old-tool"),
		apt(5, core.StatusOK, []string{"libvlc5"}, "vlc"),
		apt(4, core.StatusOK, []string{"libvlc5"}, "htop"), // duplicate dependent is merged
		apt(3, core.StatusFailed, nil, "failed-one"),       // failures are never restored
		apt(2, core.StatusDryRun, nil, "dry-one"),
		{Time: now.AddDate(0, 0, -1), Status: core.StatusOK, Action: core.Action{Kind: core.ActionCommand, Cmd: []string{"npm", "uninstall", "-g", "typescript"}}},
		{Time: now.AddDate(0, 0, -1), Status: core.StatusOK, Action: core.Action{Kind: core.ActionCommand, Cmd: []string{"npm", "uninstall", "-g", "typescript"}}},
		{Time: now, Status: core.StatusOK, Action: core.Action{Kind: core.ActionDeletePath, Path: "/x"}},
	}
	all := core.ReinstallPlan(entries, time.Time{})
	if len(all) != 2 || all[0] != "sudo apt install htop libvlc5 old-tool vlc" || all[1] != "npm install -g typescript" {
		t.Errorf("all = %q", all)
	}
	recent := core.ReinstallPlan(entries, now.AddDate(0, 0, -10))
	if len(recent) != 2 || strings.Contains(recent[0], "old-tool") {
		t.Errorf("recent = %q", recent)
	}
	if got := core.ReinstallPlan(nil, time.Time{}); len(got) != 0 {
		t.Errorf("empty log = %q", got)
	}
}

func TestExecuteRecordsAndReturnsWhatWasRemovedTogether(t *testing.T) {
	eng, _, _ := newEngine(t)
	pp := &previewPriv{note: core.AlsoRemovedMarker + " 2 dependent package(s): libvlc5, vlc-data."}
	eng.Priv = pp
	items := []core.Item{{ID: "v", Title: "VLC", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptUninstall, Args: []string{"vlc"}}}}
	out := eng.Execute(t.Context(), items, core.ExecOptions{})
	if out[0].Status != core.StatusOK || strings.Join(out[0].AlsoRemoved, ",") != "libvlc5,vlc-data" || !strings.Contains(out[0].Message, "Also removed: libvlc5, vlc-data") {
		t.Fatalf("outcome = %+v", out[0])
	}
	entries, err := core.ReadLog(eng.Log.Path(), 0)
	if err != nil || len(entries) != 1 {
		t.Fatalf("log = %v, %v", entries, err)
	}
	plan := core.ReinstallPlan(entries, time.Time{})
	if len(plan) != 1 || plan[0] != "sudo apt install libvlc5 vlc vlc-data" {
		t.Errorf("plan = %q", plan)
	}
}
