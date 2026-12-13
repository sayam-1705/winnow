// Package explain holds the "explain this item" database. Every item Winnow
// shows carries an explanation produced from a rule in rules.json: what it
// is, why it exists, what happens if it is removed, and how to undo that.
// The rules are plain JSON so the community can improve them without
// touching Go code.
package explain

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/sayam-1705/winnow/internal/core"
)

//go:embed rules.json
var rulesJSON []byte

var (
	once    sync.Once
	rules   map[string]core.Explanation
	loadErr error
)

func load() {
	once.Do(func() {
		loadErr = json.Unmarshal(rulesJSON, &rules)
	})
}

// Keys returns every rule key, sorted.
func Keys() []string {
	load()
	keys := make([]string, 0, len(rules))
	for k := range rules {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Fill returns the explanation for key with {placeholders} replaced by the
// matching entries in vars.
func Fill(key string, vars map[string]string) (core.Explanation, error) {
	load()
	if loadErr != nil {
		return core.Explanation{}, fmt.Errorf("explain rules are corrupt: %w", loadErr)
	}
	r, ok := rules[key]
	if !ok {
		return core.Explanation{}, fmt.Errorf("no explanation rule %q", key)
	}
	sub := func(s string) string {
		for k, v := range vars {
			s = strings.ReplaceAll(s, "{"+k+"}", v)
		}
		return s
	}
	return core.Explanation{
		What:      sub(r.What),
		Why:       sub(r.Why),
		IfRemoved: sub(r.IfRemoved),
		Undo:      sub(r.Undo),
	}, nil
}

// Must is Fill with key/value pairs instead of a map. It panics on a
// missing rule, which the engine turns into a scanner error and the tests
// catch immediately.
func Must(key string, kv ...string) core.Explanation {
	vars := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		vars[kv[i]] = kv[i+1]
	}
	e, err := Fill(key, vars)
	if err != nil {
		panic(err)
	}
	return e
}
