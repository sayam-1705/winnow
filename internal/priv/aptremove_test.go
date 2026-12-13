package priv

import (
	"context"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

const dpkgFull = "" +
	"ii |htop|3.3.0|430|no|optional|process viewer\n" +
	"ii |vlc|3.0|9000|no|optional|media player\n" +
	"ii |libvlc5|3.0|900|no|optional|vlc library\n" +
	"ii |bash|5.2|1500|yes|required|shell\n" +
	"ii |ubuntu-desktop|1.5|10|no|optional|desktop meta package\n" +
	"ii |linux-image-6.8.0-45-generic|6.8|14000|no|optional|running kernel\n" +
	"ii |linux-headers-6.8.0-45|6.8|80000|no|optional|running kernel headers\n" +
	"rc |gone|1.0|5|no|optional|removed, config left\n"

func aptRemoveValidator(t *testing.T) (*Validator, func(args string, sim string)) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W "+core.DpkgFullFormat, dpkgFull)
	return v, func(args, sim string) { fr.On("apt-get -s remove "+args, sim) }
}

func TestAptRemoveValid(t *testing.T) {
	v, sim := aptRemoveValidator(t)
	sim("htop", "Reading package lists...\nRemv htop [3.3.0]\n")
	p, err := v.Validate(context.Background(), core.OpAptRemove, []string{"htop"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Argv, " "); got != "apt-get -y remove htop" {
		t.Errorf("argv = %q", got)
	}
	if p.Note != "" {
		t.Errorf("no dependents, so no note, got %q", p.Note)
	}
	if len(p.Env) != 1 || p.Env[0] != "DEBIAN_FRONTEND=noninteractive" {
		t.Errorf("env = %v", p.Env)
	}
}

func TestAptRemoveListsDependentsInNote(t *testing.T) {
	v, sim := aptRemoveValidator(t)
	sim("vlc", "Remv vlc [3.0]\nRemv libvlc5:amd64 [3.0]\n")
	p, err := v.Validate(context.Background(), core.OpAptRemove, []string{"vlc"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Note, "1 dependent") || !strings.Contains(p.Note, "libvlc5") || strings.Contains(p.Note, "libvlc5:amd64") {
		t.Errorf("note = %q", p.Note)
	}
}

func TestAptRemoveRefusals(t *testing.T) {
	v, sim := aptRemoveValidator(t)
	ctx := context.Background()
	sim("htop", "Remv htop [3.3.0]\n")
	sim("vlc", "Remv vlc [3.0]\nRemv ubuntu-desktop [1.5]\n")
	sim("libvlc5", "Remv libvlc5 [3.0]\nRemv linux-headers-6.8.0-45 [6.8]\n")

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"not installed", []string{"nothere"}, "not an installed package"},
		{"removed but configured", []string{"gone"}, "not an installed package"},
		{"essential", []string{"bash"}, "refusing"},
		{"protected meta package", []string{"ubuntu-desktop"}, "refusing"},
		{"cascade into a protected package", []string{"vlc"}, "ubuntu-desktop"},
		{"cascade into the running kernel", []string{"libvlc5"}, "running kernel"},
		{"option injection", []string{"-s", "htop"}, ""},
		{"empty", nil, ""},
		{"shell metacharacters", []string{"htop;rm"}, ""},
		{"mixed good and protected", []string{"htop", "bash"}, "refusing"},
	}
	for _, c := range cases {
		_, err := v.Validate(ctx, core.OpAptRemove, c.args)
		if err == nil {
			t.Errorf("%s: %v must be refused", c.name, c.args)
			continue
		}
		if c.want != "" && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q should mention %q", c.name, err, c.want)
		}
	}
}

func TestAptRemoveSimulationFailureRefuses(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W "+core.DpkgFullFormat, dpkgFull)
	// no simulation registered: the fake runner fails the unexpected command
	if _, err := v.Validate(context.Background(), core.OpAptRemove, []string{"htop"}); err == nil {
		t.Error("if apt cannot simulate the removal, nothing may be removed")
	}
}

func TestAptRemoveBatchSimulatesTogether(t *testing.T) {
	v, sim := aptRemoveValidator(t)
	sim("htop vlc", "Remv htop [3.3.0]\nRemv vlc [3.0]\nRemv libvlc5 [3.0]\n")
	p, err := v.Validate(context.Background(), core.OpAptRemove, []string{"htop", "vlc"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Argv, " "); got != "apt-get -y remove htop vlc" {
		t.Errorf("argv = %q", got)
	}
	if !strings.Contains(p.Note, "libvlc5") || strings.Contains(p.Note, "vlc,") {
		t.Errorf("only packages that were not asked for belong in the note: %q", p.Note)
	}
}

func TestClientPreviewReturnsNote(t *testing.T) {
	v, sim := aptRemoveValidator(t)
	sim("vlc", "Remv vlc [3.0]\nRemv libvlc5 [3.0]\n")
	c := &Client{V: v, Self: "/usr/bin/winnow", IsRoot: func() bool { return false }, Trusted: func(string) error { return nil },
		Exec: func(context.Context, string, ...string) error { t.Fatal("preview must never execute"); return nil }}
	note, err := c.Preview(context.Background(), core.OpAptRemove, []string{"vlc"})
	if err != nil || !strings.Contains(note, "libvlc5") {
		t.Errorf("Preview = %q, %v", note, err)
	}
	if _, err := c.Preview(context.Background(), core.OpAptRemove, []string{"bash"}); err == nil {
		t.Error("Preview must refuse protected packages")
	}
}

func TestAptRemoveGoesThroughPkexec(t *testing.T) {
	v, sim := aptRemoveValidator(t)
	sim("htop", "Remv htop [3.3.0]\n")
	var name string
	var args []string
	c := &Client{V: v, Self: "/usr/bin/winnow", IsRoot: func() bool { return false }, Trusted: func(string) error { return nil },
		Exec: func(_ context.Context, n string, a ...string) error { name, args = n, a; return nil }}
	if err := c.Do(context.Background(), core.OpAptRemove, []string{"htop"}); err != nil {
		t.Fatal(err)
	}
	if name != "pkexec" || strings.Join(args, " ") != "/usr/bin/winnow helper apt-remove htop" {
		t.Errorf("invocation = %s %v", name, args)
	}
}
