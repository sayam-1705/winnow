package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var osLstat = os.Lstat

// Errors returned by the Guard.
var (
	// ErrProtected means the path is on the never-touch list.
	ErrProtected = errors.New("protected path")
	// ErrUnsafe means the path failed a structural safety check.
	ErrUnsafe = errors.New("unsafe path")
	// ErrCannotTrash means the item cannot be moved to the Trash.
	ErrCannotTrash = errors.New("cannot move to Trash")
)

// Guard is the single gate every filesystem deletion passes through. It
// refuses system directories, secrets, symlink tricks and mount points, and
// only allows deletion under an explicit allow-list of roots.
type Guard struct {
	root    string
	home    string
	tree    []string        // nothing at or below these may be deleted
	exact   map[string]bool // these directories themselves may not be deleted
	allowed []string        // deletion is only permitted below these
	// Now is used for Trash timestamps; tests may override it.
	Now func() time.Time
}

// NewGuard builds a Guard for the given root and home. root is "/" in
// production. Extra allowed roots (for user-chosen scan folders outside the
// home folder) can be added.
func NewGuard(root, home string, extraAllowed ...string) *Guard {
	g := &Guard{
		root:  filepath.Clean(root),
		home:  filepath.Clean(home),
		exact: map[string]bool{},
		Now:   time.Now,
	}
	sys := func(p string) string { return filepath.Join(g.root, p) }
	hm := func(p string) string { return filepath.Join(g.home, p) }

	for _, p := range []string{
		"/boot", "/dev", "/etc", "/proc", "/sys", "/usr", "/bin", "/sbin",
		"/lib", "/lib32", "/lib64", "/libx32", "/snap",
		"/var/lib/dpkg", "/var/lib/apt", "/var/lib/docker", "/var/lib/snapd/snaps",
		"/root/.ssh",
	} {
		g.tree = append(g.tree, sys(p))
	}
	for _, p := range []string{
		".ssh", ".gnupg", ".config", ".local/share/keyrings", ".thunderbird",
		".mozilla", ".password-store", ".aws", ".kube",
	} {
		g.tree = append(g.tree, hm(p))
	}

	for _, p := range []string{
		"/", "/home", "/root", "/var", "/var/lib", "/var/cache", "/var/log",
		"/var/tmp", "/var/crash", "/tmp", "/opt", "/srv", "/mnt", "/media", "/run",
	} {
		g.exact[sys(p)] = true
	}
	g.exact[g.home] = true
	for _, p := range []string{
		".cache", ".local", ".local/share", ".local/state", ".local/share/Trash",
		"Documents", "Desktop", "Downloads", "Pictures", "Music", "Videos",
		"Public", "Templates",
	} {
		g.exact[hm(p)] = true
	}

	for _, p := range []string{
		"/tmp", "/var/tmp", "/var/crash", "/var/log", "/var/cache",
		"/var/lib/systemd/coredump", "/var/lib/snapd/cache",
	} {
		g.allowed = append(g.allowed, sys(p))
	}
	g.allowed = append(g.allowed, g.home)
	for _, p := range extraAllowed {
		g.allowed = append(g.allowed, filepath.Clean(p))
	}
	return g
}

func within(base, p string) bool {
	if base == "/" {
		return filepath.IsAbs(p)
	}
	return p == base || strings.HasPrefix(p, base+string(filepath.Separator))
}

// Check returns nil if path may be deleted, or an error explaining why not.
func (g *Guard) Check(path string) error { return g.check(path, false, false) }

// CheckAppData is like Check but also lets through the folders of
// AppDataTable below ~/.config (the leftovers of an uninstalled application).
// Only actions marked AppData use it; everything else in ~/.config stays
// protected, including the folders of applications that are still installed.
func (g *Guard) CheckAppData(path string) error { return g.check(path, false, true) }

// CheckContents is like Check but for emptying a directory whose children
// (not the directory itself) will be removed.
func (g *Guard) CheckContents(path string) error { return g.check(path, true, false) }

func (g *Guard) check(path string, contentsOnly, appData bool) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %q is not absolute", ErrUnsafe, path)
	}
	clean := filepath.Clean(path)
	if !within(g.root, clean) {
		return fmt.Errorf("%w: %s is outside %s", ErrUnsafe, clean, g.root)
	}
	// Refuse anything reached through a symlinked parent: the lexical path
	// and the resolved path must agree, so a link cannot redirect a delete.
	parent := filepath.Dir(clean)
	rp, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("%w: cannot resolve %s: %v", ErrUnsafe, parent, err)
	}
	if rp != parent {
		return fmt.Errorf("%w: %s passes through a symlink (%s)", ErrUnsafe, clean, rp)
	}
	for _, tp := range g.tree {
		if within(tp, clean) {
			if tp == filepath.Join(g.home, ".config") {
				if IsConfigCachePath(g.home, clean) {
					continue // a known cache folder of an application
				}
				if appData && IsAppDataPath(g.home, clean) {
					continue // a leftover folder named in AppDataTable
				}
			}
			return fmt.Errorf("%w: %s is inside %s", ErrProtected, clean, tp)
		}
	}
	if !contentsOnly && g.exact[clean] {
		return fmt.Errorf("%w: %s itself may not be deleted", ErrProtected, clean)
	}
	for _, ar := range g.allowed {
		if within(ar, clean) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is not in a location Winnow may clean", ErrUnsafe, clean)
}

// CanTrash reports whether path can be moved to the Trash (it must be inside
// the home folder and not already in the Trash).
func (g *Guard) CanTrash(path string) bool {
	trash := filepath.Join(g.home, ".local", "share", "Trash")
	return within(g.home, filepath.Clean(path)) && !within(trash, filepath.Clean(path))
}

// RemoveOptions controls Guard.Remove.
type RemoveOptions struct {
	Trash    bool // move to the Trash instead of deleting
	Contents bool // remove children, keep the directory
	AppData  bool // also allow the AppDataTable folders of ~/.config (see CheckAppData)
}

// RemoveResult reports what Remove did.
type RemoveResult struct {
	Freed   int64 // bytes permanently deleted
	Trashed int64 // bytes moved to the Trash (not yet freed)
}

// Remove deletes or trashes path after passing it through the safety checks.
func (g *Guard) Remove(ctx context.Context, path string, opt RemoveOptions) (RemoveResult, error) {
	var res RemoveResult
	if opt.Contents {
		if err := g.CheckContents(path); err != nil {
			return res, err
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return res, nil
			}
			return res, err
		}
		var errs []error
		for _, e := range entries {
			r, err := g.Remove(ctx, filepath.Join(path, e.Name()), RemoveOptions{Trash: opt.Trash})
			res.Freed += r.Freed
			res.Trashed += r.Trashed
			if err != nil {
				errs = append(errs, err)
			}
		}
		return res, errors.Join(errs...)
	}

	if err := g.check(path, false, opt.AppData); err != nil {
		return res, err
	}
	path = filepath.Clean(path)
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return res, nil // already gone
		}
		return res, err
	}
	size, crossDev, err := treeInfo(ctx, path, fi)
	if err != nil {
		return res, err
	}
	if crossDev {
		return res, fmt.Errorf("%w: %s contains another filesystem (mount point)", ErrUnsafe, path)
	}
	if mountPoint(path, fi) {
		return res, fmt.Errorf("%w: %s is a mount point", ErrUnsafe, path)
	}

	if opt.Trash {
		if err := g.trash(path); err != nil {
			return res, err
		}
		res.Trashed = size
		return res, nil
	}
	if err := removeAll(path); err != nil {
		return res, err
	}
	res.Freed = size
	return res, nil
}

// treeInfo returns the size of path and whether any directory below it lives
// on a different device (a nested mount).
func treeInfo(ctx context.Context, path string, top fs.FileInfo) (int64, bool, error) {
	if !top.IsDir() {
		return top.Size(), false, nil
	}
	topDev := devOf(top)
	var size int64
	cross := false
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		if d.IsDir() && devOf(fi) != topDev {
			cross = true
			return fs.SkipDir
		}
		if d.Type().IsRegular() {
			size += fi.Size()
		}
		return nil
	})
	return size, cross, err
}

func devOf(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

func mountPoint(path string, fi fs.FileInfo) bool {
	if !fi.IsDir() {
		return false
	}
	pfi, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return false
	}
	return devOf(fi) != devOf(pfi)
}

// removeAll deletes path; if that fails because of read-only directories (Go
// module caches are read-only on purpose) it makes them writable and retries.
func removeAll(path string) error {
	err := os.RemoveAll(path)
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// trash moves path into the freedesktop.org Trash in the home folder.
func (g *Guard) trash(path string) error {
	if !g.CanTrash(path) {
		return fmt.Errorf("%w: %s is outside your home folder", ErrCannotTrash, path)
	}
	trashDir := filepath.Join(g.home, ".local", "share", "Trash")
	filesDir := filepath.Join(trashDir, "files")
	infoDir := filepath.Join(trashDir, "info")
	for _, d := range []string{filesDir, infoDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	base := filepath.Base(path)
	name := base
	for i := 1; ; i++ {
		_, e1 := os.Lstat(filepath.Join(filesDir, name))
		_, e2 := os.Lstat(filepath.Join(infoDir, name+".trashinfo"))
		if errors.Is(e1, fs.ErrNotExist) && errors.Is(e2, fs.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s.%d", base, i)
	}
	info := "[Trash Info]\nPath=" + (&url.URL{Path: path}).EscapedPath() +
		"\nDeletionDate=" + g.Now().Format("2006-01-02T15:04:05") + "\n"
	infoPath := filepath.Join(infoDir, name+".trashinfo")
	if err := os.WriteFile(infoPath, []byte(info), 0o600); err != nil {
		return err
	}
	if err := os.Rename(path, filepath.Join(filesDir, name)); err != nil {
		_ = os.Remove(infoPath)
		if errors.Is(err, syscall.EXDEV) {
			return fmt.Errorf("%w: %s is on a different filesystem than your Trash; use --permanent to delete it", ErrCannotTrash, path)
		}
		return err
	}
	return nil
}

// ConfigCacheDirs are folder names that Electron and Chromium based
// applications (VS Code, Slack, Discord, browsers...) use for disposable data
// inside ~/.config/<app>. ~/.config as a whole stays protected because it
// holds settings, logins and extensions; only these folders are cleanable.
var ConfigCacheDirs = map[string]bool{
	"Cache": true, "Code Cache": true, "GPUCache": true, "CachedData": true,
	"CachedExtensions": true, "CachedExtensionVSIXs": true, "CachedProfilesData": true,
	"DawnCache": true, "GrShaderCache": true, "ShaderCache": true,
	"CacheStorage": true, "ScriptCache": true, "logs": true,
}

// IsConfigCachePath reports whether path is, or is inside, one of the
// ConfigCacheDirs folders of an application below home/.config. The folder
// must sit at least one level below ~/.config (inside an application folder),
// so ~/.config/Cache itself or ~/.config/Code/User are never matched.
func IsConfigCachePath(home, path string) bool {
	rel, err := filepath.Rel(filepath.Join(home, ".config"), filepath.Clean(path))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i := 1; i < len(parts); i++ {
		if ConfigCacheDirs[parts[i]] {
			return true
		}
	}
	return false
}
