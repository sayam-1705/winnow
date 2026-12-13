package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sandbox builds <tmp>/home/tester and a Guard rooted in <tmp>.
func sandbox(t *testing.T) (root, home string, g *Guard) {
	t.Helper()
	r, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := filepath.Join(r, "home", "tester")
	if err := os.MkdirAll(h, 0o755); err != nil {
		t.Fatal(err)
	}
	g = NewGuard(r, h)
	g.Now = func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }
	return r, h, g
}

func TestGuardRefusesProtectedLocations(t *testing.T) {
	root, home, g := sandbox(t)
	mk := func(rel string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, rel := range []string{"etc", "usr/bin", "boot", "var/lib/dpkg", "var/lib/docker", "bin", "lib"} {
		p := filepath.Join(mk(rel), "thing")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := g.Check(p); !errors.Is(err, ErrProtected) {
			t.Errorf("Check(%s) = %v, want ErrProtected", rel, err)
		}
	}
	for _, rel := range []string{".ssh", ".gnupg", ".config/app", ".mozilla", ".aws"} {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := g.Check(filepath.Join(p, "secret")); !errors.Is(err, ErrProtected) {
			t.Errorf("Check(~/%s/secret) = %v, want ErrProtected", rel, err)
		}
	}
	for _, p := range []string{root, home, filepath.Join(root, "home"), filepath.Join(root, "var"),
		filepath.Join(root, "tmp"), filepath.Join(home, "Documents"), filepath.Join(home, ".cache")} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := g.Check(p); !errors.Is(err, ErrProtected) {
			t.Errorf("Check(%s) = %v, want ErrProtected (top-level dirs may not be deleted)", p, err)
		}
	}
}

func TestGuardAllowsOnlyAllowedRoots(t *testing.T) {
	root, home, g := sandbox(t)
	ok := []string{
		filepath.Join(root, "tmp", "x"),
		filepath.Join(root, "var", "tmp", "x"),
		filepath.Join(root, "var", "log", "syslog.1"),
		filepath.Join(root, "var", "crash", "r.crash"),
		filepath.Join(home, "Downloads", "big.iso"),
		filepath.Join(home, ".cache", "app"),
	}
	for _, p := range ok {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := g.Check(p); err != nil {
			t.Errorf("Check(%s) = %v, want nil", p, err)
		}
	}
	bad := []string{
		filepath.Join(root, "opt", "app"),
		filepath.Join(root, "srv", "data"),
		filepath.Join(root, "home", "other", "file"),
	}
	for _, p := range bad {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := g.Check(p); !errors.Is(err, ErrUnsafe) {
			t.Errorf("Check(%s) = %v, want ErrUnsafe (outside allowed roots)", p, err)
		}
	}
	if err := g.Check("/definitely/outside"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("path outside root = %v, want ErrUnsafe", err)
	}
}

func TestGuardExtraAllowedRoot(t *testing.T) {
	root, _, _ := sandbox(t)
	extra := filepath.Join(root, "data")
	if err := os.MkdirAll(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	g := NewGuard(root, filepath.Join(root, "home", "tester"), extra)
	if err := g.Check(filepath.Join(extra, "movie.mkv")); err != nil {
		t.Errorf("extra root not allowed: %v", err)
	}
}

func TestGuardRefusesSymlinkedParent(t *testing.T) {
	root, home, g := sandbox(t)
	secret := filepath.Join(root, "etc", "secret")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "key"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "Downloads-link")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(link, "key")
	if err := g.Check(target); !errors.Is(err, ErrUnsafe) {
		t.Errorf("Check through symlink = %v, want ErrUnsafe", err)
	}
	if _, err := g.Remove(context.Background(), target, RemoveOptions{}); err == nil {
		t.Error("Remove through a symlinked parent must fail")
	}
	if _, err := os.Stat(filepath.Join(secret, "key")); err != nil {
		t.Errorf("the file behind the symlink was deleted: %v", err)
	}
}

func TestRemoveSymlinkDeletesOnlyTheLink(t *testing.T) {
	root, home, g := sandbox(t)
	target := filepath.Join(root, "etc", "important")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "shortcut")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Remove(context.Background(), link, RemoveOptions{}); err != nil {
		t.Fatalf("Remove(link) = %v", err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("the link should be gone")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "keep" {
		t.Errorf("target damaged: %v %q", err, b)
	}
}

func TestRemovePermanentAndMissing(t *testing.T) {
	_, home, g := sandbox(t)
	dir := filepath.Join(home, ".cache", "app")
	mustWrite(t, filepath.Join(dir, "a.bin"), 1000, time.Now())
	mustWrite(t, filepath.Join(dir, "deep", "b.bin"), 500, time.Now())
	res, err := g.Remove(context.Background(), dir, RemoveOptions{})
	if err != nil || res.Freed != 1500 || res.Trashed != 0 {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("directory should be gone")
	}
	if _, err := g.Remove(context.Background(), dir, RemoveOptions{}); err != nil {
		t.Errorf("removing something already gone should succeed, got %v", err)
	}
}

func TestRemoveContentsKeepsDirectory(t *testing.T) {
	root, _, g := sandbox(t)
	dir := filepath.Join(root, "var", "crash")
	mustWrite(t, filepath.Join(dir, "a.crash"), 10, time.Now())
	mustWrite(t, filepath.Join(dir, "sub", "b.crash"), 20, time.Now())
	res, err := g.Remove(context.Background(), dir, RemoveOptions{Contents: true})
	if err != nil || res.Freed != 30 {
		t.Fatalf("Remove contents = %+v, %v", res, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("directory should remain and be empty: %v %v", entries, err)
	}
}

func TestRemoveReadOnlyTree(t *testing.T) {
	_, home, g := sandbox(t)
	dir := filepath.Join(home, "go", "pkg", "mod", "example.com@v1")
	mustWrite(t, filepath.Join(dir, "lib", "x.go"), 10, time.Now())
	for _, p := range []string{filepath.Join(dir, "lib", "x.go"), filepath.Join(dir, "lib"), dir} {
		if err := os.Chmod(p, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.Remove(context.Background(), dir, RemoveOptions{}); err != nil {
		t.Errorf("read-only module cache should still be removable: %v", err)
	}
}

func TestTrashMovesAndRecordsInfo(t *testing.T) {
	_, home, g := sandbox(t)
	file := filepath.Join(home, "Downloads", "old file.iso")
	mustWrite(t, file, 4096, time.Now())
	res, err := g.Remove(context.Background(), file, RemoveOptions{Trash: true})
	if err != nil || res.Trashed != 4096 || res.Freed != 0 {
		t.Fatalf("trash = %+v, %v", res, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("file should have left Downloads")
	}
	moved := filepath.Join(home, ".local", "share", "Trash", "files", "old file.iso")
	if _, err := os.Stat(moved); err != nil {
		t.Errorf("file not in Trash: %v", err)
	}
	info, err := os.ReadFile(filepath.Join(home, ".local", "share", "Trash", "info", "old file.iso.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[Trash Info]", "Path=", "old%20file.iso", "DeletionDate=2026-12-09T12:00:00"} {
		if !strings.Contains(string(info), want) {
			t.Errorf("trashinfo missing %q:\n%s", want, info)
		}
	}
}

func TestTrashNameCollision(t *testing.T) {
	_, home, g := sandbox(t)
	for i := 0; i < 3; i++ {
		f := filepath.Join(home, "Downloads", "same.txt")
		mustWrite(t, f, 10, time.Now())
		if _, err := g.Remove(context.Background(), f, RemoveOptions{Trash: true}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(home, ".local", "share", "Trash", "files"))
	if len(entries) != 3 {
		t.Errorf("expected 3 distinct trashed files, got %d", len(entries))
	}
}

func TestCannotTrashOutsideHome(t *testing.T) {
	root, _, g := sandbox(t)
	f := filepath.Join(root, "tmp", "x")
	mustWrite(t, f, 10, time.Now())
	if g.CanTrash(f) {
		t.Error("files outside home cannot be trashed")
	}
	_, err := g.Remove(context.Background(), f, RemoveOptions{Trash: true})
	if !errors.Is(err, ErrCannotTrash) {
		t.Errorf("err = %v, want ErrCannotTrash", err)
	}
	if _, serr := os.Stat(f); serr != nil {
		t.Error("the file must be untouched when trashing is refused")
	}
}

func TestGuardRefusesRelativePath(t *testing.T) {
	_, _, g := sandbox(t)
	if err := g.Check("tmp/x"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("err = %v", err)
	}
}

func TestGuardAllowsOnlyKnownCacheFoldersInConfig(t *testing.T) {
	_, home, g := sandbox(t)
	cfg := filepath.Join(home, ".config")
	mk := func(rel string) string {
		p := filepath.Join(cfg, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	allowed := []string{
		"Code/Cache", "Code/CachedData", "Code/Code Cache", "Code/GPUCache",
		"Code/logs", "google-chrome/Default/Cache", "Slack/Service Worker/CacheStorage",
		"Code/Cache/Cache_Data",
	}
	for _, rel := range allowed {
		if err := g.Check(mk(rel)); err != nil {
			t.Errorf("%s is a known cache folder and must be cleanable: %v", rel, err)
		}
	}
	// emptying a cache folder is allowed too
	if err := g.CheckContents(mk("Code/Cache")); err != nil {
		t.Errorf("CheckContents: %v", err)
	}
	refused := []string{
		"Code/User", "Code/User/settings.json", "Code/Local Storage", "Code/Preferences",
		"Code/Cookies", "Code/extensions", "google-chrome/Default/Login Data",
		"google-chrome/Default/Cookies", "Cache", "logs", "Code", "Code/Cached",
		"Code/MyCache", "gh/hosts.yml", "BraveSoftware/Brave-Browser/User Data",
	}
	for _, rel := range refused {
		p := filepath.Join(cfg, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := g.Check(p); !errors.Is(err, ErrProtected) {
			t.Errorf("%s must stay protected, got %v", rel, err)
		}
	}
	if err := g.Check(cfg); err == nil {
		t.Error("~/.config itself must stay protected")
	}
	// the exception must not leak to other protected places
	for _, rel := range []string{".ssh/Cache", ".gnupg/Cache", ".mozilla/Cache", ".aws/Cache"} {
		if err := g.Check(filepath.Join(home, rel)); err == nil {
			t.Errorf("%s must stay protected", rel)
		}
	}
}

func TestIsConfigCachePath(t *testing.T) {
	home := "/home/u"
	for p, want := range map[string]bool{
		"/home/u/.config/Code/Cache":                       true,
		"/home/u/.config/Code/Cache/x/y":                   true,
		"/home/u/.config/Cache":                            false,
		"/home/u/.config/Code/User":                        false,
		"/home/u/.config":                                  false,
		"/home/u/.local/Code/Cache":                        false,
		"/home/u/.config/../.ssh/Cache":                    false,
		"/home/u/.config/Slack/Service Worker/ScriptCache": true,
	} {
		if got := IsConfigCachePath(home, p); got != want {
			t.Errorf("IsConfigCachePath(%q) = %v, want %v", p, got, want)
		}
	}
}
