package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/scanners"
	"github.com/sayam-1705/winnow/internal/testutil"
)

const testHost = "example.com"

type fixture struct {
	srv     *Server
	h       http.Handler
	env     *core.Env
	logPath string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	env, _ := testutil.NewEnv(t)
	logPath := filepath.Join(env.Root, "state", "actions.jsonl")
	ign, err := core.LoadIgnore(filepath.Join(env.Root, "state", "ignore"))
	if err != nil {
		t.Fatal(err)
	}
	eng := &core.Engine{
		Env: env, Guard: core.NewGuard(env.Root, env.Home),
		Scanners: scanners.All(), Log: core.NewActionLog(logPath), Ignore: ign,
	}
	srv, err := NewServer(Options{Engine: eng, Version: "1.2.3", LogPath: logPath, Token: "secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	srv.AllowHost(testHost)
	return &fixture{srv: srv, h: srv.Handler(), env: env, logPath: logPath}
}

func (f *fixture) do(method, path string, body any, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	for _, m := range mods {
		m(req)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func authed(r *http.Request) {
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "secret-token"})
	if r.Method == http.MethodPost {
		r.Header.Set("X-Winnow", "1")
	}
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("bad JSON (%d): %v\n%s", rec.Code, err, rec.Body.String())
	}
}

func seed(t *testing.T, f *fixture, name string, size int) string {
	t.Helper()
	p := filepath.Join(f.env.Root, "tmp", name)
	testutil.WriteFile(t, p, size, testutil.DaysAgo(30))
	return p
}

type scanResp struct {
	Results []struct {
		Scanner struct{ ID string }
		Items   []struct {
			ID         string
			Title      string
			Selected   bool
			ActionText string `json:"action_text"`
			Explain    struct {
				What      string `json:"what"`
				Why       string `json:"why"`
				IfRemoved string `json:"if_removed"`
				Undo      string `json:"undo"`
			} `json:"explain"`
		}
	}
}

func scanTemp(t *testing.T, f *fixture) scanResp {
	t.Helper()
	rec := f.do("POST", "/api/scan", map[string]any{"scanners": []string{"temp"}}, authed)
	if rec.Code != 200 {
		t.Fatalf("scan = %d %s", rec.Code, rec.Body.String())
	}
	var r scanResp
	decode(t, rec, &r)
	return r
}

func TestAuthentication(t *testing.T) {
	f := newFixture(t)
	if rec := f.do("GET", "/api/info", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no credentials = %d, want 401", rec.Code)
	}
	if rec := f.do("GET", "/", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("index without a session = %d, want 401", rec.Code)
	}
	wrong := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName, Value: "nope"}) }
	if rec := f.do("GET", "/api/info", nil, wrong); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong cookie = %d", rec.Code)
	}
	if rec := f.do("GET", "/api/info", nil, func(r *http.Request) { r.Header.Set("X-Winnow-Token", "secret-token") }); rec.Code != 200 {
		t.Errorf("token header = %d", rec.Code)
	}
	if rec := f.do("GET", "/api/info", nil, authed); rec.Code != 200 {
		t.Errorf("cookie = %d", rec.Code)
	}
}

func TestTokenLoginSetsHardenedCookie(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/?token=secret-token", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("login = %d %v", rec.Code, rec.Header())
	}
	c := rec.Result().Cookies()
	if len(c) != 1 || c[0].Name != cookieName || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie = %+v", c)
	}
	if rec := f.do("GET", "/?token=wrong", nil); rec.Code != http.StatusForbidden {
		t.Errorf("wrong token = %d, want 403", rec.Code)
	}
}

func TestHostHeaderIsChecked(t *testing.T) {
	f := newFixture(t)
	evil := func(r *http.Request) { authed(r); r.Host = "evil.example.org" }
	if rec := f.do("GET", "/api/info", nil, evil); rec.Code != http.StatusForbidden {
		t.Errorf("foreign Host = %d, want 403 (DNS rebinding protection)", rec.Code)
	}
}

func TestPostNeedsCustomHeader(t *testing.T) {
	f := newFixture(t)
	cookieOnly := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName, Value: "secret-token"}) }
	if rec := f.do("POST", "/api/scan", map[string]any{}, cookieOnly); rec.Code != http.StatusForbidden {
		t.Errorf("POST without X-Winnow = %d, want 403 (CSRF protection)", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/", nil, authed)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Winnow") {
		t.Fatalf("index = %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP = %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", rec.Header())
	}
	for _, p := range []string{"/app.js", "/style.css"} {
		if r := f.do("GET", p, nil, authed); r.Code != 200 {
			t.Errorf("%s = %d", p, r.Code)
		}
	}
}

func TestAppOffersSelectAllAndPackageList(t *testing.T) {
	js, err := staticFS.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Select all", "Deselect all", "Select recommended", "select-all", "deselect-all", "package-list"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("app.js is missing %q", want)
		}
	}
	html, _ := staticFS.ReadFile("static/index.html")
	if !strings.Contains(string(html), `id="package-list"`) {
		t.Error("index.html needs a separate package list")
	}
}

func TestStaticFilesObeyTheirOwnCSP(t *testing.T) {
	// The CSP forbids inline scripts and styles, so the page must not use them.
	b, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if regexp.MustCompile(`<script(\s[^>]*)?>\s*[^<\s]`).MatchString(html) {
		t.Error("index.html contains an inline script, which the CSP blocks")
	}
	if strings.Contains(html, "<style") || regexp.MustCompile(`\sstyle=`).MatchString(html) {
		t.Error("index.html contains inline styles, which the CSP blocks")
	}
	js, _ := staticFS.ReadFile("static/app.js")
	if strings.Contains(string(js), "innerHTML") {
		t.Error("app.js must build the DOM with textContent, never innerHTML")
	}
	if strings.Contains(string(js), `"style"`) || strings.Contains(string(js), "setAttribute(\"style\"") {
		t.Error("app.js sets inline styles, which the CSP blocks")
	}
}

func TestInfo(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/api/info", nil, authed)
	var info struct {
		Version  string
		Kernel   string
		Scanners []core.Info
	}
	decode(t, rec, &info)
	if info.Version != "1.2.3" || info.Kernel != "6.8.0-45-generic" || len(info.Scanners) != len(scanners.All()) {
		t.Errorf("info = %+v", info)
	}
	if rec := f.do("POST", "/api/info", nil, authed); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/info = %d", rec.Code)
	}
}

func TestScanReturnsExplainedItems(t *testing.T) {
	f := newFixture(t)
	seed(t, f, "a.tar", 4096)
	r := scanTemp(t, f)
	if len(r.Results) != 1 || len(r.Results[0].Items) != 1 {
		t.Fatalf("results = %+v", r)
	}
	it := r.Results[0].Items[0]
	if !it.Selected || it.Explain.What == "" || it.Explain.IfRemoved == "" || !strings.Contains(it.ActionText, "delete permanently") {
		t.Errorf("item = %+v", it)
	}
	rec := f.do("POST", "/api/scan", map[string]any{"scanners": []string{"nope"}}, authed)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown scanner = %d", rec.Code)
	}
	if rec := f.do("POST", "/api/scan", "not-an-object", authed); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body = %d", rec.Code)
	}
}

func TestCleanOnlyRunsItemsFromItsOwnScan(t *testing.T) {
	f := newFixture(t)
	victim := filepath.Join(f.env.Home, "Documents", "thesis.docx")
	testutil.WriteFile(t, victim, 10, testutil.DaysAgo(1))
	scanTemp(t, f)

	// The browser cannot smuggle in an action: only ids from the last scan are accepted.
	body := map[string]any{
		"ids":    []string{"temp:deadbeef00"},
		"action": map[string]any{"kind": "delete_path", "path": victim},
		"items":  []map[string]any{{"id": "x", "action": map[string]any{"kind": "delete_path", "path": victim}}},
	}
	rec := f.do("POST", "/api/clean", body, authed)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown item") {
		t.Errorf("unknown id = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("a file outside the scan was deleted!")
	}
	if rec := f.do("POST", "/api/clean", map[string]any{"ids": []string{}}, authed); rec.Code != http.StatusBadRequest {
		t.Errorf("empty selection = %d", rec.Code)
	}
}

func TestPreviewThenCleanFlow(t *testing.T) {
	f := newFixture(t)
	file := seed(t, f, "stale.bin", 3000)
	r := scanTemp(t, f)
	id := r.Results[0].Items[0].ID

	rec := f.do("POST", "/api/clean", map[string]any{"ids": []string{id}, "dry_run": true}, authed)
	var out struct{ Outcomes []core.Outcome }
	decode(t, rec, &out)
	if rec.Code != 200 || len(out.Outcomes) != 1 || out.Outcomes[0].Status != core.StatusDryRun {
		t.Fatalf("preview = %d %+v", rec.Code, out)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("preview deleted the file")
	}

	rec = f.do("POST", "/api/clean", map[string]any{"ids": []string{id, id}}, authed)
	decode(t, rec, &out)
	if rec.Code != 200 || len(out.Outcomes) != 1 || out.Outcomes[0].Status != core.StatusOK || out.Outcomes[0].Freed != 3000 {
		t.Fatalf("clean = %d %+v (duplicate ids must be de-duplicated)", rec.Code, out)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("file should be gone")
	}

	// the cleaned item is forgotten, so replaying the request is refused
	if rec := f.do("POST", "/api/clean", map[string]any{"ids": []string{id}}, authed); rec.Code != http.StatusBadRequest {
		t.Errorf("replay = %d, want 400", rec.Code)
	}

	rec = f.do("GET", "/api/log?n=5", nil, authed)
	var lg struct{ Entries []core.LogEntry }
	decode(t, rec, &lg)
	if len(lg.Entries) != 1 || lg.Entries[0].Status != core.StatusOK {
		t.Errorf("log = %+v", lg)
	}
}

func TestLogWhenEmptyIsAnEmptyList(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/api/log", nil, authed)
	if !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Errorf("empty log should encode as [], got %s", rec.Body.String())
	}
}

func TestConcurrentOperationsAreRefused(t *testing.T) {
	f := newFixture(t)
	f.srv.opMu.Lock()
	defer f.srv.opMu.Unlock()
	if rec := f.do("POST", "/api/scan", map[string]any{"scanners": []string{"temp"}}, authed); rec.Code != http.StatusConflict {
		t.Errorf("scan while busy = %d, want 409", rec.Code)
	}
	if rec := f.do("POST", "/api/clean", map[string]any{"ids": []string{"x"}}, authed); rec.Code != http.StatusConflict {
		t.Errorf("clean while busy = %d, want 409", rec.Code)
	}
}

func TestBodyIsSizeLimited(t *testing.T) {
	f := newFixture(t)
	big := strings.Repeat("a", 2<<20)
	rec := f.do("POST", "/api/clean", map[string]any{"ids": []string{big}}, authed)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("oversized body = %d, want 400", rec.Code)
	}
}

func TestCheckLoopback(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:0", "127.0.0.1:8080", "localhost:9000", "[::1]:7000"} {
		if err := checkLoopback(ok); err != nil {
			t.Errorf("%s should be allowed: %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:8080", ":8080", "192.168.1.5:80", "example.com:80", "8080", "[::]:80"} {
		if err := checkLoopback(bad); err == nil {
			t.Errorf("%s must be refused: the GUI is loopback-only", bad)
		}
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestServeEndToEnd(t *testing.T) {
	env, _ := testutil.NewEnv(t)
	eng := &core.Engine{Env: env, Guard: core.NewGuard(env.Root, env.Home), Scanners: scanners.All()}
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, Options{Engine: eng, Version: "t"}, "127.0.0.1:0", false, out) }()

	var url string
	re := regexp.MustCompile(`http://127\.0\.0\.1:\d+/\?token=[0-9a-f]+`)
	for i := 0; i < 100 && url == ""; i++ {
		url = re.FindString(out.String())
		time.Sleep(20 * time.Millisecond)
	}
	if url == "" {
		cancel()
		t.Fatalf("server never printed its URL: %q", out.String())
	}

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) != 1 {
		t.Fatalf("login = %d cookies=%v", resp.StatusCode, resp.Cookies())
	}
	base := url[:strings.Index(url, "/?token")]
	req, _ := http.NewRequest("GET", base+"/api/info", nil)
	req.AddCookie(resp.Cookies()[0])
	resp2, err := client.Do(req)
	if err != nil || resp2.StatusCode != 200 {
		t.Fatalf("authenticated request failed: %v %v", resp2, err)
	}
	resp2.Body.Close()

	// A request that reaches the port with a foreign Host header is refused.
	req3, _ := http.NewRequest("GET", base+"/api/info", nil)
	req3.Host = "attacker.example"
	req3.AddCookie(resp.Cookies()[0])
	if resp3, err := client.Do(req3); err == nil {
		if resp3.StatusCode != http.StatusForbidden {
			t.Errorf("foreign host over the wire = %d", resp3.StatusCode)
		}
		resp3.Body.Close()
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop after the context was cancelled")
	}
}

func TestServeRefusesNonLoopback(t *testing.T) {
	err := Serve(context.Background(), Options{}, "0.0.0.0:0", false, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("err = %v", err)
	}
}

func TestIgnoreHidesAnItemAndCanBeUndone(t *testing.T) {
	f := newFixture(t)
	testutil.WriteFile(t, filepath.Join(f.env.Root, "tmp", "old.tar"), 4096, testutil.DaysAgo(30))
	var scan struct {
		Results []ResultView `json:"results"`
	}
	decode(t, f.do("POST", "/api/scan", map[string]any{"scanners": []string{"temp"}}, authed), &scan)
	if len(scan.Results) != 1 || len(scan.Results[0].Items) != 1 {
		t.Fatalf("scan: %+v", scan)
	}
	id := scan.Results[0].Items[0].ID

	if rec := f.do("POST", "/api/ignore", map[string]any{"id": "temp:0000000000"}, authed); rec.Code != http.StatusBadRequest {
		t.Errorf("an id from no scan must be refused, got %d", rec.Code)
	}
	if rec := f.do("POST", "/api/ignore", map[string]any{"id": id}, authed); rec.Code != http.StatusOK {
		t.Fatalf("ignore = %d %s", rec.Code, rec.Body.String())
	}
	// the hidden item is no longer cleanable from this scan, and stays hidden on the next
	if rec := f.do("POST", "/api/clean", map[string]any{"ids": []string{id}, "dry_run": true}, authed); rec.Code != http.StatusBadRequest {
		t.Errorf("hidden item must not be cleanable, got %d", rec.Code)
	}
	decode(t, f.do("POST", "/api/scan", map[string]any{"scanners": []string{"temp"}}, authed), &scan)
	if len(scan.Results[0].Items) != 0 || scan.Results[0].Ignored != 1 {
		t.Errorf("rescan: %+v", scan.Results[0])
	}
	var list struct {
		Entries []core.IgnoredItem `json:"entries"`
	}
	decode(t, f.do("GET", "/api/ignore", nil, authed), &list)
	if len(list.Entries) != 1 || list.Entries[0].ID != id {
		t.Fatalf("list: %+v", list)
	}
	if rec := f.do("POST", "/api/ignore", map[string]any{"id": id, "undo": true}, authed); rec.Code != http.StatusOK {
		t.Fatalf("undo = %d", rec.Code)
	}
	if rec := f.do("POST", "/api/ignore", map[string]any{"id": id, "undo": true}, authed); rec.Code != http.StatusNotFound {
		t.Errorf("second undo = %d", rec.Code)
	}
	decode(t, f.do("POST", "/api/scan", map[string]any{"scanners": []string{"temp"}}, authed), &scan)
	if len(scan.Results[0].Items) != 1 {
		t.Error("item should be back")
	}
}

func TestIgnoreNeedsAuthAndHeader(t *testing.T) {
	f := newFixture(t)
	if rec := f.do("POST", "/api/ignore", map[string]any{"id": "x"}); rec.Code == http.StatusOK {
		t.Error("unauthenticated ignore must fail")
	}
	noHeader := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName, Value: "secret-token"}) }
	if rec := f.do("POST", "/api/ignore", map[string]any{"id": "x"}, noHeader); rec.Code == http.StatusOK {
		t.Error("POST without X-Winnow must fail")
	}
}

func TestAppIsKeyboardAndScreenReaderFriendly(t *testing.T) {
	html, _ := staticFS.ReadFile("static/index.html")
	js, _ := staticFS.ReadFile("static/app.js")
	css, _ := staticFS.ReadFile("static/style.css")
	for _, want := range []string{`class="skip-link"`, `id="main"`, `aria-live="polite"`, `role="status"`, `aria-labelledby="confirm-title"`, `aria-labelledby="hidden-title"`, `id="btn-hidden"`} {
		if !strings.Contains(string(html), want) {
			t.Errorf("index.html is missing %q", want)
		}
	}
	for _, want := range []string{`"aria-controls"`, `"aria-expanded"`, `"aria-label": "Hide "`, `aria-busy`, "/api/ignore"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("app.js is missing %q", want)
		}
	}
	for _, want := range []string{":focus-visible", "prefers-reduced-motion", "forced-colors"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("style.css is missing %q", want)
		}
	}
	if strings.Contains(string(css), "outline: none") && !strings.Contains(string(css), "#results:focus") {
		t.Error("outline must only be removed from programmatic focus targets")
	}
}
