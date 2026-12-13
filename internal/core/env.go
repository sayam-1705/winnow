package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Runner runs external commands. It exists so scanners can be tested with
// canned command output instead of a real Ubuntu system.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	Has(name string) bool
}

// ExecRunner is the real Runner. Commands run with a C locale so that their
// output is stable and parseable.
type ExecRunner struct{}

// Run executes name with args and returns stdout.
func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			err = fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(ee.Stderr)))
		}
	}
	return out, err
}

// Has reports whether name is on PATH.
func (ExecRunner) Has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Config holds tunable thresholds. See DefaultConfig.
type Config struct {
	TmpAge           time.Duration `json:"tmp_age"`
	LargeSize        int64         `json:"large_size"`
	LargeAge         time.Duration `json:"large_age"`
	DupMinSize       int64         `json:"dup_min_size"`
	NodeModulesAge   time.Duration `json:"node_modules_age"`
	JournalKeep      string        `json:"journal_keep"`
	JournalKeepBytes int64         `json:"journal_keep_bytes"`
	MaxItems         int           `json:"max_items"`
	// ScanRoots are the folders walked by the large-file, duplicate and
	// project-folder scanners. Empty means the home folder.
	ScanRoots []string `json:"scan_roots"`
	// Exclude lists path prefixes that scanners must skip.
	Exclude []string `json:"exclude"`
}

// DefaultConfig returns the default thresholds.
func DefaultConfig() Config {
	return Config{
		TmpAge:           7 * 24 * time.Hour,
		LargeSize:        500 << 20,
		LargeAge:         90 * 24 * time.Hour,
		DupMinSize:       1 << 20,
		NodeModulesAge:   90 * 24 * time.Hour,
		JournalKeep:      "200M",
		JournalKeepBytes: 200 << 20,
		MaxItems:         100,
	}
}

// Env is everything a scanner may look at. Root is "/" in production; tests
// point it at a temporary directory.
type Env struct {
	Root   string
	Home   string
	UID    int
	Kernel string // output of `uname -r`
	Now    func() time.Time
	Run    Runner
	Cfg    Config
}

// NewEnv builds the production environment for the current user.
func NewEnv() (*Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("finding home folder: %w", err)
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	kernel := ""
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		kernel = strings.TrimSpace(string(b))
	}
	return &Env{
		Root:   "/",
		Home:   home,
		UID:    os.Geteuid(),
		Kernel: kernel,
		Now:    time.Now,
		Run:    ExecRunner{},
		Cfg:    DefaultConfig(),
	}, nil
}

// Path maps an absolute system path such as "/var/log" under Root.
func (e *Env) Path(p string) string { return filepath.Join(e.Root, p) }

// Roots returns the folders user-content scanners should walk.
func (e *Env) Roots() []string {
	if len(e.Cfg.ScanRoots) == 0 {
		return []string{e.Home}
	}
	return e.Cfg.ScanRoots
}

// Excluded reports whether p falls under an excluded prefix.
func (e *Env) Excluded(p string) bool {
	for _, ex := range e.Cfg.Exclude {
		if ex == "" {
			continue
		}
		if within(filepath.Clean(ex), p) {
			return true
		}
	}
	return false
}
