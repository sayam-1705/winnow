package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ConfigDir returns $XDG_CONFIG_HOME/winnow, or ~/.config/winnow.
func ConfigDir(home string) string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "winnow")
}

// ConfigPath is the settings file; IgnorePath the list of hidden items.
func ConfigPath(home string) string { return filepath.Join(ConfigDir(home), "config.toml") }

// IgnorePath is the file listing items the user asked Winnow to stop showing.
func IgnorePath(home string) string { return filepath.Join(ConfigDir(home), "ignore") }

// FileSettings are the values of the config file that do not live in Config.
type FileSettings struct {
	MaxRisk     string   // default for `winnow clean --max-risk`
	JournalKeep string   // e.g. "200M"
	Roots       []string // default for --root
	Exclude     []string // default for --exclude
}

const maxConfigBytes = 64 << 10

var configKeyRe = regexp.MustCompile(`^[a-z][a-z_]*$`)

// ConfigTemplate is what `winnow config --init` writes: every setting,
// commented out, with its default.
const ConfigTemplate = `# Winnow settings. Every line is optional; command-line options override them.
# Durations: 7d, 12w, 1y.  Sizes: 500M, 2G (binary), 500MB (decimal).

# Highest risk that "winnow clean" selects by default: "low", "medium" or "high".
# max_risk = "low"

# Age before entries in /tmp are listed.
# tmp_age = "7d"

# Large old files: minimum size and minimum age without modification.
# large_size = "500M"
# large_age = "90d"

# Smallest file the duplicate finder looks at.
# dup_min_size = "1M"

# Idle time before a project's node_modules is listed.
# node_modules_age = "90d"

# Journal size kept when vacuuming (a number and K, M or G).
# journal_keep = "200M"

# Most items listed per scanner.
# max_items = 100

# Folders the deep scanners walk (default: your home folder) and folders to skip.
# roots = ["~/Projects", "~/Downloads"]
# exclude = ["~/Projects/keep-forever"]
`

// LoadFileSettings reads the config file at path into cfg and returns the
// remaining settings. A missing file is not an error. Unknown keys and bad
// values are, with the line number, so typos never go unnoticed.
func LoadFileSettings(path string, cfg *Config) (FileSettings, error) {
	var fsx FileSettings
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fsx, nil
		}
		return fsx, err
	}
	if len(b) > maxConfigBytes {
		return fsx, fmt.Errorf("%s is larger than %d KiB", path, maxConfigBytes>>10)
	}
	if err := parseConfig(string(b), cfg, &fsx); err != nil {
		return FileSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	return fsx, nil
}

func parseConfig(text string, cfg *Config, out *FileSettings) error {
	seen := map[string]bool{}
	for n, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(stripComment(raw))
		if line == "" {
			continue
		}
		fail := func(format string, a ...any) error {
			return fmt.Errorf("line %d: %s", n+1, fmt.Sprintf(format, a...))
		}
		if strings.HasPrefix(line, "[") && !strings.Contains(line, "=") {
			return fail("sections are not supported; use plain key = value lines")
		}
		key, val, ok := strings.Cut(line, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if !ok || !configKeyRe.MatchString(key) || val == "" {
			return fail("expected key = value, got %q", line)
		}
		if seen[key] {
			return fail("%s is set twice", key)
		}
		seen[key] = true

		switch key {
		case "max_risk", "tmp_age", "large_size", "large_age", "dup_min_size", "node_modules_age", "journal_keep":
			s, err := configString(val)
			if err != nil {
				return fail("%s: %v", key, err)
			}
			if err := applyConfigString(key, s, cfg, out); err != nil {
				return fail("%s: %v", key, err)
			}
		case "max_items":
			v, err := strconv.Atoi(val)
			if err != nil || v < 1 || v > 10000 {
				return fail("max_items must be a whole number from 1 to 10000")
			}
			cfg.MaxItems = v
		case "roots", "exclude":
			list, err := configList(val)
			if err != nil {
				return fail("%s: %v", key, err)
			}
			if key == "roots" {
				out.Roots = list
			} else {
				out.Exclude = list
			}
		default:
			return fail("unknown setting %q", key)
		}
	}
	return nil
}

func applyConfigString(key, s string, cfg *Config, out *FileSettings) error {
	dur := func(d *time.Duration) error {
		v, err := ParseDuration(s)
		if err != nil {
			return err
		}
		if v <= 0 {
			return errors.New("must be greater than zero")
		}
		*d = time.Duration(v)
		return nil
	}
	size := func(p *int64) error {
		v, err := ParseSize(s)
		if err != nil {
			return err
		}
		if v <= 0 {
			return errors.New("must be greater than zero")
		}
		*p = v
		return nil
	}
	switch key {
	case "max_risk":
		if _, err := ParseRisk(s); err != nil {
			return err
		}
		out.MaxRisk = s
	case "journal_keep":
		if !journalKeepRe.MatchString(s) {
			return fmt.Errorf("must be a number followed by K, M or G (for example 200M), got %q", s)
		}
		out.JournalKeep = s
	case "tmp_age":
		return dur((*time.Duration)(&cfg.TmpAge))
	case "large_age":
		return dur((*time.Duration)(&cfg.LargeAge))
	case "node_modules_age":
		return dur((*time.Duration)(&cfg.NodeModulesAge))
	case "large_size":
		return size(&cfg.LargeSize)
	case "dup_min_size":
		return size(&cfg.DupMinSize)
	}
	return nil
}

var journalKeepRe = regexp.MustCompile(`^[0-9]{1,6}[KMG]$`)

// stripComment removes a trailing # comment that is not inside quotes.
func stripComment(s string) string {
	var quote rune
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#':
			return s[:i]
		}
	}
	return s
}

// configString parses "double" or 'single' quoted text.
func configString(v string) (string, error) {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		s, err := strconv.Unquote(v)
		if err != nil {
			return "", fmt.Errorf("bad string %s", v)
		}
		return s, nil
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' && !strings.Contains(v[1:len(v)-1], "'") {
		return v[1 : len(v)-1], nil
	}
	return "", fmt.Errorf("text must be in quotes, got %s", v)
}

// configList parses ["a", "b"] on one line.
func configList(v string) ([]string, error) {
	if len(v) < 2 || v[0] != '[' || v[len(v)-1] != ']' {
		return nil, errors.New(`a list looks like ["a", "b"]`)
	}
	inner := strings.TrimSpace(v[1 : len(v)-1])
	if inner == "" {
		return nil, nil
	}
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() error {
		item := strings.TrimSpace(cur.String())
		cur.Reset()
		if item == "" {
			return nil // allows a trailing comma
		}
		s, err := configString(item)
		if err != nil {
			return err
		}
		if s == "" {
			return errors.New("empty entries are not allowed")
		}
		out = append(out, s)
		return nil
	}
	for _, r := range inner {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote = r
			cur.WriteRune(r)
		case r == ',':
			if err := flush(); err != nil {
				return nil, err
			}
		default:
			cur.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote")
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}
