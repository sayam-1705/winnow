package priv

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// safePath is where the helper looks for the tools it runs (apt-get, dpkg,
// snap, journalctl). It never uses the caller's PATH.
const safePath = "/usr/sbin:/usr/bin:/sbin:/bin"

// safeDirs is a variable only so tests can point it at stub tools.
var safeDirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// resolveTool finds name in the fixed system directories. A name that already
// contains a slash is refused: plans only ever name bare tools.
func resolveTool(name string) (string, error) {
	return resolveToolIn(safeDirs, name)
}

func resolveToolIn(dirs []string, name string) (string, error) {
	if name == "" || filepath.Base(name) != name {
		return "", fmt.Errorf("refusing to run %q: tools are looked up by bare name only", name)
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s was not found in %s", name, safePath)
}

// cleanEnv is the environment privileged commands run with: nothing is
// inherited, so LD_PRELOAD, PATH tricks, proxy variables or a hostile locale
// cannot influence a root process.
func cleanEnv(extra []string) []string {
	env := []string{"PATH=" + safePath, "LC_ALL=C", "HOME=/root"}
	return append(env, extra...)
}

// TrustedBinary reports whether the program at path may be started as root
// through pkexec. pkexec asks for the administrator password and then runs
// the file as root, so the file, and every folder above it, must belong to
// root and not be writable by anyone else (a sticky folder such as /tmp does
// not count). Otherwise another program running as you could swap the file
// between the password prompt and the launch. Installing Winnow from the .deb
// (or with make install) always satisfies this.
func TrustedBinary(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("cannot resolve %s: %w", path, err)
	}
	check := func(p string, isDir bool) error {
		fi, err := os.Stat(p)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return errors.New("cannot read file ownership on this platform")
		}
		if st.Uid != 0 {
			return fmt.Errorf("%s is not owned by root", p)
		}
		if fi.Mode().Perm()&0o022 != 0 && !(isDir && fi.Mode()&os.ModeSticky != 0) {
			return fmt.Errorf("%s can be modified by users other than root", p)
		}
		return nil
	}
	if err := check(real, false); err != nil {
		return err
	}
	for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
		if err := check(dir, true); err != nil {
			return err
		}
		if dir == "/" || dir == "." {
			return nil
		}
	}
}
