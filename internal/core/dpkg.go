package core

import (
	"strconv"
	"strings"
)

// DpkgFullFormat asks dpkg-query for everything Winnow needs to know about
// each package, separated by "|". The summary comes last because it is free
// text.
const DpkgFullFormat = "-f=${db:Status-Abbrev}|${Package}|${Version}|${Installed-Size}|${Essential}|${Priority}|${binary:Summary}\n"

// DpkgPackage is one row of `dpkg-query -W` in DpkgFullFormat.
type DpkgPackage struct {
	Status    string // "ii" = installed, "rc" = removed but configured
	Name      string
	Version   string
	SizeKB    int64
	Essential string
	Priority  string
	Summary   string
}

// ParseDpkgFull parses the output of `dpkg-query -W DpkgFullFormat`.
func ParseDpkgFull(out string) []DpkgPackage {
	var pkgs []DpkgPackage
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "|", 7)
		if len(f) < 7 {
			continue
		}
		p := DpkgPackage{
			Status:    strings.TrimSpace(f[0]),
			Name:      strings.TrimSpace(f[1]),
			Version:   strings.TrimSpace(f[2]),
			Essential: strings.TrimSpace(f[4]),
			Priority:  strings.TrimSpace(f[5]),
			Summary:   strings.TrimSpace(f[6]),
		}
		if p.Name == "" {
			continue
		}
		p.SizeKB, _ = strconv.ParseInt(strings.TrimSpace(f[3]), 10, 64)
		pkgs = append(pkgs, p)
	}
	return pkgs
}

var protectedNames = map[string]bool{
	"apt": true, "dpkg": true, "sudo": true, "snapd": true, "bash": true,
	"coreutils": true, "libc6": true, "login": true, "passwd": true,
	"util-linux": true, "mount": true, "dbus": true, "pkexec": true,
	"polkitd": true, "policykit-1": true, "cloud-init": true,
	"network-manager": true, "netplan.io": true, "openssh-server": true,
	"gdm3": true, "gnome-shell": true, "xorg": true, "xserver-xorg": true,
	"initramfs-tools": true, "python3": true, "python3-apt": true,
	"perl": true, "winnow": true,
}

// protectedPrefixes cover families of packages (desktop and server meta
// packages, kernels, the bootloader, systemd) that must never be removed
// from a package list.
var protectedPrefixes = []string{
	"ubuntu-", "linux-image", "linux-modules", "linux-generic", "linux-firmware",
	"grub", "shim", "systemd", "libc6", "initramfs",
}

// ProtectedReason returns why Winnow must never remove a package, or "" if
// it may be offered. It is used both to list packages as report-only and by
// the privileged helper, which refuses to remove anything protected, even
// as a side effect of removing something else.
func ProtectedReason(name, essential, priority string) string {
	if strings.EqualFold(essential, "yes") {
		return "marked Essential by Ubuntu; the system cannot work without it"
	}
	switch strings.ToLower(priority) {
	case "required":
		return "has priority 'required': part of the minimal working system"
	case "important":
		return "has priority 'important': a core system package"
	}
	if protectedNames[name] {
		return "a core system component"
	}
	for _, p := range protectedPrefixes {
		if strings.HasPrefix(name, p) {
			return "part of the Ubuntu base system, kernel or boot process"
		}
	}
	return ""
}

// DpkgMaintainerFormat lists the maintainer of every package. It is how
// Winnow tells software from Ubuntu's own archive apart from software that
// came from a vendor's repository or a downloaded .deb file.
const DpkgMaintainerFormat = "-f=${db:Status-Abbrev}|${Package}|${Maintainer}\n"

// ParseDpkgMaintainers returns package name -> maintainer for installed packages.
func ParseDpkgMaintainers(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "|", 3)
		if len(f) < 3 || strings.TrimSpace(f[0]) != "ii" {
			continue
		}
		m[strings.TrimSpace(f[1])] = strings.TrimSpace(f[2])
	}
	return m
}

// IsDistroMaintainer reports whether a package comes from Ubuntu or Debian,
// as opposed to a vendor such as Docker, Microsoft or MongoDB.
func IsDistroMaintainer(maintainer string) bool {
	m := strings.ToLower(maintainer)
	return strings.Contains(m, "ubuntu") || strings.Contains(m, "debian")
}
