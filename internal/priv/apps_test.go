package priv

import (
	"context"
	"strings"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

func TestAptUninstallRemovesDependenciesToo(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W "+core.DpkgFullFormat,
		"ii |mongodb-org|8.0|10|no|optional|MongoDB\nii |mongodb-org-server|8.0|90000|no|optional|server\nii |bash|5.2|1500|yes|required|shell\n")
	fr.On("apt-get -s remove --auto-remove mongodb-org", "Remv mongodb-org [8.0]\nRemv mongodb-org-server [8.0]\n")
	p, err := v.Validate(context.Background(), core.OpAptUninstall, []string{"mongodb-org"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Argv, " "); got != "apt-get -y remove --auto-remove mongodb-org" {
		t.Errorf("argv = %q", got)
	}
	if !strings.Contains(p.Note, "mongodb-org-server") {
		t.Errorf("the note must list what else goes: %q", p.Note)
	}
}

func TestAptUninstallKeepsEveryProtection(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("dpkg-query -W "+core.DpkgFullFormat,
		"ii |code|1.95|300000|no|optional|VS Code\nii |bash|5.2|1500|yes|required|shell\nii |ubuntu-desktop|1|1|no|optional|meta\n")
	// auto-remove would sweep up a protected package: refuse the whole thing
	fr.On("apt-get -s remove --auto-remove code", "Remv code [1.95]\nRemv ubuntu-desktop [1]\n")
	ctx := context.Background()
	if _, err := v.Validate(ctx, core.OpAptUninstall, []string{"code"}); err == nil || !strings.Contains(err.Error(), "ubuntu-desktop") {
		t.Errorf("a cascade into a protected package must be refused, got %v", err)
	}
	for _, args := range [][]string{{"bash"}, {"ubuntu-desktop"}, {"-s"}, {"nothere"}, nil} {
		if _, err := v.Validate(ctx, core.OpAptUninstall, args); err == nil {
			t.Errorf("%v must be refused", args)
		}
	}
}

const snapListOut = `Name     Version  Rev   Tracking       Publisher   Notes
core22   20240111 1380  latest/stable  canonical✓  base
snapd    2.62     1111  latest/stable  canonical✓  snapd
firefox  125.0    3836  latest/stable  mozilla✓    -
firefox  124.0    3779  latest/stable  mozilla✓    disabled
`

func TestSnapRemoveApp(t *testing.T) {
	v, fr := newValidator(t)
	fr.On("snap list", snapListOut)
	ctx := context.Background()
	p, err := v.Validate(ctx, core.OpSnapRemoveApp, []string{"firefox"})
	if err != nil || strings.Join(p.Argv, " ") != "snap remove firefox" {
		t.Errorf("plan = %+v, %v", p, err)
	}
	for _, args := range [][]string{{"core22"}, {"snapd"}, {"nothere"}, {"firefox", "core22"}, {"--purge"}, {"Fire fox"}, nil} {
		if _, err := v.Validate(ctx, core.OpSnapRemoveApp, args); err == nil {
			t.Errorf("%v must be refused", args)
		}
	}
}
