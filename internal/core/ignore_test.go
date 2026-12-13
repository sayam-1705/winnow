package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayam-1705/winnow/internal/core"
)

func TestIgnoreAddRemoveRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "ignore")
	l, err := core.LoadIgnore(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Add("usercache:1a2b3c4d5e", "big\ncache  "); err != nil {
		t.Fatal(err)
	}
	if err := l.Add("apt:ffffffffff", ""); err != nil {
		t.Fatal(err)
	}
	l2, err := core.LoadIgnore(p)
	if err != nil {
		t.Fatal(err)
	}
	if !l2.Has("usercache:1a2b3c4d5e") || !l2.Has("apt:ffffffffff") {
		t.Fatalf("not persisted: %v", l2.Entries())
	}
	if e := l2.Entries(); e[1].Title != "big cache" {
		t.Errorf("titles are flattened to one line: %+v", e)
	}
	if ok, err := l2.Remove("apt:ffffffffff"); !ok || err != nil {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if ok, _ := l2.Remove("apt:ffffffffff"); ok {
		t.Error("removing twice must report false")
	}
	if _, err := os.Stat(p + ".tmp"); err == nil {
		t.Error("temp file left behind")
	}
}

func TestIgnoreRejectsBadIDsAndDropsHandEditedJunk(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ignore")
	os.WriteFile(p, []byte("# header\nnot an id\n../../etc:1234567890\napt:1a2b3c4d5e # ok\n*\n"), 0o644)
	l, err := core.LoadIgnore(p)
	if err != nil {
		t.Fatal(err)
	}
	if e := l.Entries(); len(e) != 1 || e[0].ID != "apt:1a2b3c4d5e" {
		t.Fatalf("entries %+v", e)
	}
	for _, bad := range []string{"", "apt", "apt:xyz", "APT:1a2b3c4d5e", "apt:1a2b3c4d5", "apt:1a2b3c4d5e0", "a b:1a2b3c4d5e"} {
		if err := l.Add(bad, ""); err == nil {
			t.Errorf("Add(%q) must fail", bad)
		}
	}
}

func TestIgnoreNilIsSafe(t *testing.T) {
	var l *core.IgnoreList
	if l.Has("apt:1a2b3c4d5e") {
		t.Error("nil list hides nothing")
	}
}

func TestEngineHidesIgnoredItems(t *testing.T) {
	items := []core.Item{
		{ID: "demo:1a2b3c4d5e", Title: "keep me out", Size: 10, Risk: core.RiskLow},
		{ID: "demo:aaaaaaaaaa", Title: "show me", Size: 20, Risk: core.RiskLow},
	}
	sc := stubScanner{info: core.Info{ID: "demo", Name: "Demo"}, items: items}
	eng, _, _ := newEngine(t, sc)
	l, _ := core.LoadIgnore(filepath.Join(t.TempDir(), "ignore"))
	l.Add("demo:1a2b3c4d5e", "keep me out")
	eng.Ignore = l
	res, err := eng.Scan(context.Background(), []string{"demo"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res[0].Items) != 1 || res[0].Items[0].Title != "show me" || res[0].Ignored != 1 {
		t.Fatalf("%+v", res[0])
	}
	if core.TotalBytes(res[0].Items) != 20 {
		t.Error("hidden items must not count towards the total")
	}
}
