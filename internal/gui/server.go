// Package gui serves Winnow's graphical interface: a small web app embedded
// in the binary and bound to the loopback interface only. It is protected by
// a random per-run token, a Host check (against DNS rebinding) and a custom
// header on every state-changing request (against cross-site requests). The
// server executes only items from its own most recent scan, looked up by id,
// never actions sent by the browser.
package gui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayam-1705/winnow/internal/core"
)

//go:embed static/*
var staticFS embed.FS

// Options configures a Server.
type Options struct {
	Engine  *core.Engine
	Version string
	LogPath string
	// Token overrides the generated session token (tests).
	Token string
}

// Server is the GUI backend.
type Server struct {
	opt   Options
	token string
	hosts map[string]bool

	opMu  sync.Mutex // held while a scan or clean runs
	mu    sync.Mutex // guards items
	items map[string]core.Item
}

// NewServer creates a Server with a fresh session token.
func NewServer(opt Options) (*Server, error) {
	tok := opt.Token
	if tok == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		tok = hex.EncodeToString(b)
	}
	return &Server{opt: opt, token: tok, hosts: map[string]bool{}, items: map[string]core.Item{}}, nil
}

// Token returns the session token.
func (s *Server) Token() string { return s.token }

// AllowHost permits requests whose Host header equals host.
func (s *Server) AllowHost(host string) { s.hosts[host] = true }

const cookieName = "winnow_session"

func (s *Server) tokenOK(v string) bool {
	return subtle.ConstantTimeCompare([]byte(v), []byte(s.token)) == 1
}

func (s *Server) authed(r *http.Request) bool {
	if c, err := r.Cookie(cookieName); err == nil && s.tokenOK(c.Value) {
		return true
	}
	return s.tokenOK(r.Header.Get("X-Winnow-Token"))
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	mux.HandleFunc("/api/info", s.handleInfo)
	mux.HandleFunc("/api/scan", s.handleScan)
	mux.HandleFunc("/api/clean", s.handleClean)
	mux.HandleFunc("/api/log", s.handleLog)
	mux.HandleFunc("/api/ignore", s.handleIgnore)
	return s.protect(mux)
}

func (s *Server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hosts[r.Host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; frame-ancestors 'none'")

		if r.URL.Path == "/" {
			if tok := r.URL.Query().Get("token"); tok != "" {
				if !s.tokenOK(tok) {
					http.Error(w, "invalid token", http.StatusForbidden)
					return
				}
				http.SetCookie(w, &http.Cookie{
					Name: cookieName, Value: s.token, Path: "/",
					HttpOnly: true, SameSite: http.SameSiteStrictMode,
				})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
		if !s.authed(r) {
			http.Error(w, "Open the address printed by 'winnow gui' to start a session.", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-Winnow") != "1" {
				http.Error(w, "missing X-Winnow header", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// ItemView is an Item plus the human readable action.
type ItemView struct {
	core.Item
	ActionText string `json:"action_text"`
	Selected   bool   `json:"selected"`
}

// ResultView is one scanner's result.
type ResultView struct {
	Scanner    core.Info  `json:"scanner"`
	Items      []ItemView `json:"items"`
	Error      string     `json:"error,omitempty"`
	TotalBytes int64      `json:"total_bytes"`
	Ignored    int        `json:"ignored,omitempty"`
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	eng := s.opt.Engine
	var infos []core.Info
	for _, sc := range eng.Scanners {
		infos = append(infos, sc.Info())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  s.opt.Version,
		"scanners": infos,
		"kernel":   eng.Env.Kernel,
		"home":     eng.Env.Home,
		"is_root":  eng.Env.UID == 0,
	})
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req struct {
		Scanners []string `json:"scanners"`
		Deep     bool     `json:"deep"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if !s.opMu.TryLock() {
		writeErr(w, http.StatusConflict, "another scan or clean is still running")
		return
	}
	defer s.opMu.Unlock()

	results, err := s.opt.Engine.Scan(r.Context(), req.Scanners, req.Deep)
	if err != nil && len(results) == 0 {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	items := map[string]core.Item{}
	views := make([]ResultView, len(results))
	for i, res := range results {
		v := ResultView{Scanner: res.Scanner, Error: res.Error, TotalBytes: core.TotalBytes(res.Items), Ignored: res.Ignored, Items: []ItemView{}}
		for _, it := range res.Items {
			items[it.ID] = it
			v.Items = append(v.Items, ItemView{Item: it, ActionText: core.DescribeAction(it.Action), Selected: it.DefaultSelected()})
		}
		views[i] = v
	}
	s.mu.Lock()
	s.items = items
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"results": views})
}

func (s *Server) handleClean(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	var req struct {
		IDs       []string `json:"ids"`
		DryRun    bool     `json:"dry_run"`
		Permanent bool     `json:"permanent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if len(req.IDs) == 0 {
		writeErr(w, http.StatusBadRequest, "no items selected")
		return
	}
	if !s.opMu.TryLock() {
		writeErr(w, http.StatusConflict, "another scan or clean is still running")
		return
	}
	defer s.opMu.Unlock()

	s.mu.Lock()
	var items []core.Item
	seen := map[string]bool{}
	for _, id := range req.IDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		it, ok := s.items[id]
		if !ok {
			s.mu.Unlock()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("unknown item %q: scan again", id))
			return
		}
		items = append(items, it)
	}
	s.mu.Unlock()

	// A real clean must finish even if the browser tab is closed halfway.
	ctx := r.Context()
	if !req.DryRun {
		ctx = context.WithoutCancel(ctx)
	}
	outcomes := s.opt.Engine.Execute(ctx, items, core.ExecOptions{DryRun: req.DryRun, Permanent: req.Permanent})
	if !req.DryRun {
		s.mu.Lock()
		for _, o := range outcomes {
			if o.Status == core.StatusOK {
				delete(s.items, o.ItemID)
			}
		}
		s.mu.Unlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{"outcomes": outcomes})
}

// handleIgnore manages the "do not show this again" list.
//
//	GET                      -> {"entries": [{ID, Title}]}
//	POST {"id": ...}         -> hide an item from the last scan
//	POST {"id": ..., "undo": true} -> show it again
//
// Hiding only works for ids the last scan returned, so the browser cannot
// write arbitrary text into the list.
func (s *Server) handleIgnore(w http.ResponseWriter, r *http.Request) {
	list := s.opt.Engine.Ignore
	if list == nil {
		writeErr(w, http.StatusNotImplemented, "the ignore list is not available")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"entries": list.Entries()})
	case http.MethodPost:
		var req struct {
			ID   string `json:"id"`
			Undo bool   `json:"undo"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
			return
		}
		if req.Undo {
			ok, err := list.Remove(req.ID)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if !ok {
				writeErr(w, http.StatusNotFound, "that item is not hidden")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		s.mu.Lock()
		it, ok := s.items[req.ID]
		s.mu.Unlock()
		if !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("unknown item %q: scan again", req.ID))
			return
		}
		if err := list.Add(it.ID, it.Title); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.mu.Lock()
		delete(s.items, it.ID)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "GET or POST only")
	}
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	n := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("n")); err == nil && v > 0 && v <= 1000 {
		n = v
	}
	entries, err := core.ReadLog(s.opt.LogPath, n)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]logEntryView, 0, len(entries))
	for _, e := range entries {
		views = append(views, logEntryView{LogEntry: e, Reinstall: core.ReinstallCommand(e.Action, e.AlsoRemoved)})
	}
	// The restore list always covers the whole log, not just the entries shown.
	all, _ := core.ReadLog(s.opt.LogPath, 0)
	plan := core.ReinstallPlan(all, time.Time{})
	if plan == nil {
		plan = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": views, "reinstall": plan})
}

// logEntryView is a log entry plus the command that would restore it.
type logEntryView struct {
	core.LogEntry
	Reinstall string `json:"reinstall,omitempty"`
}

// checkLoopback rejects listen addresses that are reachable from the network.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid address %q: %w", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing to listen on %q: the GUI is only allowed on a loopback address (127.0.0.1)", addr)
}

// Serve starts the GUI and blocks until ctx is cancelled.
func Serve(ctx context.Context, opt Options, addr string, openBrowser bool, out io.Writer) error {
	if err := checkLoopback(addr); err != nil {
		return err
	}
	srv, err := NewServer(opt)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	for _, h := range []string{"127.0.0.1", "localhost", "[::1]"} {
		srv.AllowHost(h + ":" + port)
	}
	url := fmt.Sprintf("http://127.0.0.1:%s/?token=%s", port, srv.Token())

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Fprintf(out, "Winnow is running at:\n  %s\nPress Ctrl+C to stop.\n", url)
	if openBrowser {
		if _, err := exec.LookPath("xdg-open"); err == nil {
			_ = exec.Command("xdg-open", url).Start()
		} else {
			fmt.Fprintln(out, "(xdg-open not found; open the address above in your browser)")
		}
	}

	errCh := make(chan error, 1)
	go func() { errCh <- hs.Serve(ln) }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := hs.Shutdown(shutdown); err != nil {
			_ = hs.Close()
		}
		err := <-errCh
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

var _ = strings.TrimSpace
