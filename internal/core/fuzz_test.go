package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fuzz targets double as ordinary tests: `go test` runs their seed
// corpus. Run a target for real with, for example:
//
//	go test ./internal/core -fuzz=FuzzParseDpkgFull -fuzztime=30s

func FuzzParseDpkgFull(f *testing.F) {
	f.Add("ii |htop|3.3.0|430|no|optional|viewer\n")
	f.Add("rc ||||||\n|||||||\n")
	f.Add("ii |a|b|-5|yes|required|x|y|z\n\x00\xff")
	f.Fuzz(func(t *testing.T, s string) {
		for _, p := range ParseDpkgFull(s) {
			if p.Name == "" {
				t.Fatalf("a package without a name was returned: %+v", p)
			}
			_ = ProtectedReason(p.Name, p.Essential, p.Priority)
		}
		_ = ParseDpkgMaintainers(s)
		_ = IsDistroMaintainer(s)
	})
}

func FuzzParseSnapApps(f *testing.F) {
	f.Add("Name Version Rev Tracking Publisher Notes\nfirefox 125 1 latest mozilla -\n")
	f.Add("a b c d e disabled\n\n   \n")
	f.Fuzz(func(t *testing.T, s string) {
		for _, a := range ParseSnapApps(s) {
			if a.Name == "" || strings.Contains(a.Notes, "disabled") {
				t.Fatalf("bad row %+v", a)
			}
			_ = SnapProtectedReason(a.Name, a.Notes)
		}
	})
}

func FuzzKernelParsing(f *testing.F) {
	f.Add("linux-image-6.8.0-45-generic")
	f.Add("6.8.0-45-generic")
	f.Add("linux-headers--")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		if ver, _, ok := ParseKernelPackage(s); ok && ver == "" {
			t.Fatalf("%q parsed as a kernel package with an empty version", s)
		}
		_ = KernelBaseVersion(s)
	})
}

func FuzzParseSizeAndDuration(f *testing.F) {
	for _, s := range []string{"1M", "500MB", "1.5G", "-1", "7d", "12w", "1y", "", "999999999999999999999G", "NaN"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if n, err := ParseSize(s); err == nil && n < 0 {
			t.Fatalf("ParseSize(%q) = %d without an error", s, n)
		}
		if d, err := ParseDuration(s); err == nil && d < 0 {
			t.Fatalf("ParseDuration(%q) = %v without an error", s, d)
		}
		_ = FormatSize(int64(len(s)) << 40)
		_ = FormatAge(time.Duration(len(s)) * time.Hour)
	})
}

// FuzzGuardCheck throws hostile path strings at the Guard. Whatever it is
// given, if the Guard says "yes" the path must really be outside every
// protected location.
func FuzzGuardCheck(f *testing.F) {
	for _, s := range []string{
		"", ".", "..", "../..", "/etc/passwd", ".ssh/id_rsa", ".config/Code/User/settings.json",
		".config/Code/Cache", ".config/Code/../../.ssh", ".config/x/Cache/../../../.ssh/id_rsa",
		"Documents", "../etc", "a/../../../usr/bin", ".cache", "\x00", ".config//Code//Cache/",
		".config/Code/Cache/../User", "tmp/../etc/shadow",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, rel string) {
		root := t.TempDir()
		home := filepath.Join(root, "home", "u")
		for _, d := range []string{"etc", "usr/bin", "boot", "tmp", "home/u/.ssh", "home/u/.gnupg", "home/u/.config/Code/Cache", "home/u/.config/Code/User", "home/u/.cache", "home/u/Documents"} {
			if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		g := NewGuard(root, home)
		for _, base := range []string{root, home, filepath.Join(home, ".config"), filepath.Join(home, ".config", "Code"), "/"} {
			p := base + string(filepath.Separator) + rel
			if g.Check(p) != nil {
				continue
			}
			c := filepath.Clean(p)
			for _, forbidden := range []string{"etc", "usr", "boot", "home/u/.ssh", "home/u/.gnupg", "home/u/.config/Code/User"} {
				if within(filepath.Join(root, forbidden), c) {
					t.Fatalf("Guard allowed %q (cleans to %q) inside protected %s", p, c, forbidden)
				}
			}
			if !within(root, c) {
				t.Fatalf("Guard allowed %q outside the root", p)
			}
			if c == home || c == root || c == filepath.Join(home, ".config") {
				t.Fatalf("Guard allowed deleting the container %q itself", c)
			}
		}
	})
}
