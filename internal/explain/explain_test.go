package explain

import (
	"regexp"
	"strings"
	"testing"
)

var (
	placeholderRe    = regexp.MustCompile(`\{[a-z_]+\}`)
	wholePlaceholder = regexp.MustCompile(`^\{[a-z_]+\}$`)
)

func TestEveryRuleIsComplete(t *testing.T) {
	keys := Keys()
	if len(keys) < 20 {
		t.Fatalf("only %d rules loaded; rules.json looks truncated", len(keys))
	}
	for _, k := range keys {
		e, err := Fill(k, nil)
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		for name, text := range map[string]string{"what": e.What, "why": e.Why, "if_removed": e.IfRemoved, "undo": e.Undo} {
			if strings.TrimSpace(text) == "" {
				t.Errorf("rule %q has an empty %q field", k, name)
			}
			// A field that is nothing but a placeholder (dev.cache) is filled
			// in by the scanner from its own table.
			if wholePlaceholder.MatchString(text) {
				continue
			}
			if len(text) < 12 {
				t.Errorf("rule %q field %q is suspiciously short: %q", k, name, text)
			}
		}
	}
}

func TestFillReplacesPlaceholders(t *testing.T) {
	e, err := Fill("temp.entry", map[string]string{"name": "build.tar", "tmpdir": "/tmp", "age": "12 days"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.What, "build.tar") || !strings.Contains(e.What, "12 days") {
		t.Errorf("placeholders not replaced: %q", e.What)
	}
	if placeholderRe.MatchString(e.What + e.Why + e.IfRemoved + e.Undo) {
		t.Errorf("unreplaced placeholder left in %+v", e)
	}
}

func TestFillMissingRule(t *testing.T) {
	if _, err := Fill("no.such.rule", nil); err == nil {
		t.Error("expected an error for an unknown rule")
	}
}

func TestMustPanicsOnMissingRule(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Must should panic for an unknown rule")
		}
	}()
	Must("no.such.rule")
}

func TestMustPairs(t *testing.T) {
	e := Must("kernel.old", "version", "6.8.0-40")
	if !strings.Contains(e.What, "6.8.0-40") {
		t.Errorf("Must did not substitute: %q", e.What)
	}
}

func TestRiskyRulesSayWhatIsLost(t *testing.T) {
	// Rules for data that cannot be recreated must be honest about it.
	for _, k := range []string{"docker.volume", "large.file", "dup.set", "trash"} {
		e := Must(k, "name", "x", "size", "1 MiB", "age", "1 year", "count", "2", "keep", "/a")
		text := strings.ToLower(e.IfRemoved + " " + e.Undo)
		if !strings.Contains(text, "deleted") && !strings.Contains(text, "trash") && !strings.Contains(text, "gone") &&
			!strings.Contains(text, "recover") && !strings.Contains(text, "restore") {
			t.Errorf("rule %q does not explain the consequence clearly: %q", k, text)
		}
	}
}
