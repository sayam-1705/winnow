package core

import (
	"regexp"
	"strconv"
)

var kernelPkgRe = regexp.MustCompile(
	`^linux-(?:image(?:-unsigned)?|headers|modules(?:-extra)?|tools|cloud-tools|buildinfo)-(\d+\.\d+\.\d+-\d+)(?:-([a-z0-9]+(?:-[a-z0-9]+)*))?$`)

var kernelVerRe = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)-(\d+)`)

// ParseKernelPackage splits a versioned kernel package name such as
// "linux-image-6.8.0-45-generic" into its version ("6.8.0-45") and flavour
// ("generic"). Meta packages like "linux-image-generic" are not matched.
func ParseKernelPackage(pkg string) (version, flavour string, ok bool) {
	m := kernelPkgRe.FindStringSubmatch(pkg)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// KernelBaseVersion extracts "6.8.0-45" from a release string such as
// "6.8.0-45-generic" (the output of uname -r).
func KernelBaseVersion(release string) string {
	m := kernelVerRe.FindStringSubmatch(release)
	if m == nil {
		return ""
	}
	return m[1] + "." + m[2] + "." + m[3] + "-" + m[4]
}

// CompareKernelVersions compares two "a.b.c-d" versions numerically and
// returns -1, 0 or 1. Unparseable versions sort lowest.
func CompareKernelVersions(a, b string) int {
	pa, pb := kernelTuple(a), kernelTuple(b)
	for i := range pa {
		switch {
		case pa[i] < pb[i]:
			return -1
		case pa[i] > pb[i]:
			return 1
		}
	}
	return 0
}

func kernelTuple(v string) [4]int {
	var t [4]int
	m := kernelVerRe.FindStringSubmatch(v)
	if m == nil {
		return t
	}
	for i := 0; i < 4; i++ {
		t[i], _ = strconv.Atoi(m[i+1])
	}
	return t
}
