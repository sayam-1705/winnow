package core_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

func TestParseDpkgFull(t *testing.T) {
	out := "ii |htop|3.3.0-4|430|no|optional|interactive process viewer\n" +
		"rc |oldpkg|1.0|12|no|optional|removed but configured\n" +
		"ii |bash|5.2|1500|yes|required|GNU shell | with a pipe in the summary\n" +
		"garbage line\n" +
		"ii ||1|2|no|optional|nameless rows are dropped\n"
	pkgs := core.ParseDpkgFull(out)
	if len(pkgs) != 3 {
		t.Fatalf("parsed %d packages, want 3: %+v", len(pkgs), pkgs)
	}
	h := pkgs[0]
	if h.Status != "ii" || h.Name != "htop" || h.Version != "3.3.0-4" || h.SizeKB != 430 || h.Priority != "optional" || h.Summary != "interactive process viewer" {
		t.Errorf("htop parsed as %+v", h)
	}
	if pkgs[1].Status != "rc" {
		t.Errorf("rc package parsed as %+v", pkgs[1])
	}
	if pkgs[2].Essential != "yes" || !strings.Contains(pkgs[2].Summary, "with a pipe") {
		t.Errorf("a pipe inside the summary must stay in the summary: %+v", pkgs[2])
	}
}

func TestProtectedReason(t *testing.T) {
	protected := []struct{ name, essential, priority string }{
		{"coreutils", "yes", "required"},
		{"something", "yes", "optional"},
		{"something", "no", "required"},
		{"something", "no", "important"},
		{"sudo", "no", "optional"},
		{"python3", "no", "optional"},
		{"ubuntu-desktop", "no", "optional"},
		{"linux-generic", "no", "optional"},
		{"grub-efi-amd64", "no", "optional"},
		{"systemd-resolved", "no", "optional"},
		{"winnow", "no", "optional"},
	}
	for _, p := range protected {
		if core.ProtectedReason(p.name, p.essential, p.priority) == "" {
			t.Errorf("%+v must be protected", p)
		}
	}
	for _, name := range []string{"htop", "vlc", "nodejs", "git", "docker.io", "python3-numpy"} {
		if r := core.ProtectedReason(name, "no", "optional"); r != "" {
			t.Errorf("%s must be removable, got %q", name, r)
		}
	}
}

type inventoryStub struct{}

func (inventoryStub) Info() core.Info { return core.Info{ID: "inv", Inventory: true} }
func (inventoryStub) Scan(context.Context, *core.Env) ([]core.Item, error) {
	return []core.Item{{ID: "inv:1", Size: 5}}, nil
}

func TestSelectSkipsInventoryUnlessNamed(t *testing.T) {
	quick := stubScanner{info: core.Info{ID: "quick"}}
	eng, _, _ := newEngine(t, quick, inventoryStub{})

	for _, deep := range []bool{false, true} {
		sel, err := eng.Select(nil, deep)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sel {
			if s.Info().Inventory {
				t.Errorf("inventory scanner %s must never run unless named (deep=%v)", s.Info().ID, deep)
			}
		}
	}
	sel, err := eng.Select([]string{"inv"}, false)
	if err != nil || len(sel) != 1 || sel[0].Info().ID != "inv" {
		t.Errorf("a named inventory scanner must run, got %v, %v", sel, err)
	}
}

type previewPriv struct {
	fakePriv
	note string
}

func (p *previewPriv) Preview(_ context.Context, op string, _ []string) (string, error) {
	if op == "bad-op" {
		return "", errString("refused by helper")
	}
	return p.note, nil
}

type errString string

func (e errString) Error() string { return string(e) }

func TestExecuteDryRunShowsPrivNote(t *testing.T) {
	eng, _, _ := newEngine(t)
	pp := &previewPriv{note: "This also removes 2 dependent package(s): a, b."}
	eng.Priv = pp
	items := []core.Item{
		{ID: "p", Title: "htop", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptRemove, Args: []string{"htop"}}},
		{ID: "x", Title: "bad", Action: core.Action{Kind: core.ActionPrivOp, Op: "bad-op"}},
	}
	out := eng.Execute(context.Background(), items, core.ExecOptions{DryRun: true})
	if out[0].Status != core.StatusDryRun || !strings.Contains(out[0].Message, "also removes 2 dependent") {
		t.Errorf("dry run must show the side-effect note: %+v", out[0])
	}
	if out[1].Status != core.StatusFailed {
		t.Errorf("a refused preview must fail: %+v", out[1])
	}
	if len(pp.calls) != 0 {
		t.Errorf("dry run must not execute, ran %v", pp.calls)
	}
}

func TestAptRemoveIsBatched(t *testing.T) {
	eng, _, fp := newEngine(t)
	items := []core.Item{
		{ID: "1", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptRemove, Args: []string{"htop"}}},
		{ID: "2", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptRemove, Args: []string{"vlc"}}},
		{ID: "3", Action: core.Action{Kind: core.ActionPrivOp, Op: core.OpAptRemove, Args: []string{"tmux"}}},
	}
	out := eng.Execute(context.Background(), items, core.ExecOptions{})
	for _, o := range out {
		if o.Status != core.StatusOK {
			t.Errorf("%s = %+v", o.ItemID, o)
		}
	}
	if len(fp.calls) != 1 || len(fp.argsSeen[0]) != 3 {
		t.Errorf("three apt-remove items should be one privileged call with 3 packages, got %v %v", fp.calls, fp.argsSeen)
	}
}

func TestParseDpkgMaintainersAndDistro(t *testing.T) {
	m := core.ParseDpkgMaintainers("ii |code|Microsoft Corporation <vscode-linux@microsoft.com>\n" +
		"ii |bash|Ubuntu Developers <ubuntu-devel-discuss@lists.ubuntu.com>\n" +
		"rc |old|Somebody <x@y>\nnot a row\n")
	if len(m) != 2 || m["code"] == "" || m["old"] != "" {
		t.Errorf("maintainers = %v", m)
	}
	for name, want := range map[string]bool{
		"Ubuntu Developers <ubuntu-devel-discuss@lists.ubuntu.com>": true,
		"Debian Python Team <team@tracker.debian.org>":              true,
		"Docker <support@docker.com>":                               false,
		"Microsoft Corporation <vscode-linux@microsoft.com>":        false,
		"MongoDB Inc. <packaging@mongodb.com>":                      false,
	} {
		if got := core.IsDistroMaintainer(name); got != want {
			t.Errorf("IsDistroMaintainer(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParseSnapAppsAndProtection(t *testing.T) {
	apps := core.ParseSnapApps(`Name      Version   Rev   Tracking       Publisher   Notes
core22    20240111  1380  latest/stable  canonical✓  base
firefox   125.0     3836  latest/stable  mozilla✓    -
firefox   124.0     3779  latest/stable  mozilla✓    disabled
snapd     2.62      1111  latest/stable  canonical✓  snapd
gnome-42-2204 0+git 176  latest/stable  canonical✓  -
vlc       3.0.20    3777  latest/stable  videolan✓   -
`)
	if len(apps) != 5 {
		t.Fatalf("disabled revisions must be skipped, got %+v", apps)
	}
	for _, a := range apps {
		reason := core.SnapProtectedReason(a.Name, a.Notes)
		switch a.Name {
		case "firefox", "vlc":
			if reason != "" {
				t.Errorf("%s must be removable, got %q", a.Name, reason)
			}
		default:
			if reason == "" {
				t.Errorf("%s must be protected", a.Name)
			}
		}
	}
}

func TestAptUninstallIsBatched(t *testing.T) {
	if !core.IsBatchable(core.OpAptUninstall) || core.IsBatchable(core.OpSnapRemoveApp) {
		t.Error("apt-uninstall merges into one call, snap-remove-app does not")
	}
}
