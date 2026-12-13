package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// LogEntry is one line of the action log.
type LogEntry struct {
	Time    time.Time `json:"time"`
	ItemID  string    `json:"item_id"`
	Title   string    `json:"title"`
	Action  Action    `json:"action"`
	Status  Status    `json:"status"`
	Freed   int64     `json:"freed"`
	Trashed int64     `json:"trashed"`
	Message string    `json:"message,omitempty"`
	// AlsoRemoved lists the other packages a removal took with it.
	AlsoRemoved []string `json:"also_removed,omitempty"`
}

// ActionLog appends every real (non dry-run) action to a JSON-lines file so
// there is always a record of what Winnow did.
type ActionLog struct {
	path string
	mu   sync.Mutex
}

// NewActionLog returns a log that writes to path.
func NewActionLog(path string) *ActionLog { return &ActionLog{path: path} }

// DefaultLogPath returns $XDG_STATE_HOME/winnow/actions.jsonl.
func DefaultLogPath(home string) string {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, "winnow", "actions.jsonl")
}

// Record appends an entry.
func (l *ActionLog) Record(e LogEntry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// ReadLog returns the last n entries (all if n <= 0) in chronological order.
func ReadLog(path string, n int) ([]LogEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var all []LogEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e LogEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			all = append(all, e)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if n > 0 && len(all) > n {
		all = all[len(all)-n:]
	}
	return all, nil
}

// Path returns the file the log writes to.
func (l *ActionLog) Path() string { return l.path }
