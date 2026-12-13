package core

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// IgnoreList is the set of items the user asked Winnow to stop showing. It is
// a plain text file, one item id per line with the title after a # so it stays
// readable and editable by hand:
//
//	usercache:1a2b3c4d5e   # my-big-cache
type IgnoreList struct {
	path string
	mu   sync.Mutex
	ids  map[string]string // id -> title
}

var ignoreIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]*:[0-9a-f]{10}$`)

// ValidItemID reports whether s looks like an item id such as "apt:1a2b3c4d5e".
func ValidItemID(s string) bool { return ignoreIDRe.MatchString(s) }

// LoadIgnore reads the list at path. A missing file is an empty list.
// Lines that are not valid item ids are ignored, so a hand-edit mistake can
// never hide anything by accident.
func LoadIgnore(path string) (*IgnoreList, error) {
	l := &IgnoreList{path: path, ids: map[string]string{}}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return l, nil
		}
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		id, title, _ := strings.Cut(sc.Text(), "#")
		id = strings.TrimSpace(id)
		if ValidItemID(id) {
			l.ids[id] = strings.TrimSpace(title)
		}
	}
	return l, sc.Err()
}

// Has reports whether id is hidden. It is safe to call on a nil list.
func (l *IgnoreList) Has(id string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.ids[id]
	return ok
}

// Add hides id (title is only for humans reading the file) and saves the list.
func (l *IgnoreList) Add(id, title string) error {
	if !ValidItemID(id) {
		return fmt.Errorf("%q is not an item id (ids look like apt:1a2b3c4d5e)", id)
	}
	l.mu.Lock()
	l.ids[id] = oneLine(title)
	l.mu.Unlock()
	return l.save()
}

// Remove shows id again. It reports whether it was on the list.
func (l *IgnoreList) Remove(id string) (bool, error) {
	l.mu.Lock()
	_, ok := l.ids[id]
	delete(l.ids, id)
	l.mu.Unlock()
	if !ok {
		return false, nil
	}
	return true, l.save()
}

// IgnoredItem is one entry of the list.
type IgnoredItem struct{ ID, Title string }

// Entries returns the list sorted by id.
func (l *IgnoreList) Entries() []IgnoredItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]IgnoredItem, 0, len(l.ids))
	for id, t := range l.ids {
		out = append(out, IgnoredItem{ID: id, Title: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func (l *IgnoreList) save() error {
	entries := l.Entries()
	var b strings.Builder
	b.WriteString("# Items Winnow no longer shows. One id per line; remove a line (or run\n# 'winnow ignore --remove <id>') to show the item again.\n")
	for _, e := range entries {
		if e.Title != "" {
			fmt.Fprintf(&b, "%s  # %s\n", e.ID, e.Title)
		} else {
			fmt.Fprintf(&b, "%s\n", e.ID)
		}
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.path) // never leaves a half-written list
}
