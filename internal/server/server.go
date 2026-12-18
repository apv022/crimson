// Package server is the loopback HTTP server behind the Crimson workbench:
// project files, runs, solvers and the embedded web UI.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/pyrun"
	"github.com/apv022/crimson/internal/runs"
	"github.com/apv022/crimson/internal/solver"
	"github.com/apv022/crimson/internal/spice"
	"github.com/apv022/crimson/internal/spring"
)

// Server holds the open project and live jobs.
type Server struct {
	Token      string
	Web        fs.FS
	SolversDir string
	Version    string
	Examples   fs.FS // embedded example projects (examples/<name>/...)

	mu      sync.Mutex
	proj    *project.Project
	jobs    *runs.Manager
	addr    string
	recentF string
}

// New creates a server. solversDir must already hold the helper scripts.
func New(web, examples fs.FS, solversDir, version string) *Server {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	cfg, _ := os.UserConfigDir()
	return &Server{Token: hex.EncodeToString(b), Web: web, Examples: examples, SolversDir: solversDir, Version: version,
		jobs: runs.NewManager(), recentF: filepath.Join(cfg, "crimson", "recent.json")}
}

// OpenProject opens a folder (used by the CLI argument).
func (s *Server) OpenProject(dir string) error {
	p, err := project.Open(dir)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.proj = p
	s.mu.Unlock()
	s.remember(p.Root)
	return nil
}

func (s *Server) project() *project.Project {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proj
}

// Listen binds a loopback address (port 0 picks a free one).
func (s *Server) Listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	s.addr = ln.Addr().String()
	return ln, nil
}

// URL is the address to open in a browser (carries the session token once).
func (s *Server) URL() string { return "http://" + s.addr + "/?token=" + s.Token }

// Handler returns the full HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	api := map[string]func(http.ResponseWriter, *http.Request) (any, error){
		"GET /api/state":           s.hState,
		"POST /api/project/open":   s.hOpen,
		"POST /api/project/create": s.hCreate,
		"POST /api/project/adopt":  s.hAdopt,
		"GET /api/tree":            s.hTree,
		"GET /api/file":            s.hReadFile,
		"PUT /api/file":            s.hWriteFile,
		"POST /api/file/new":       s.hNewFile,
		"POST /api/circuit/check":  s.hCircuitCheck,
		"POST /api/circuit/import": s.hCircuitImport,
		"POST /api/scene/check":    s.hSceneCheck,
		"POST /api/run":            s.hRun,
		"GET /api/job":             s.hJob,
		"POST /api/job/cancel":     s.hCancel,
		"GET /api/runs":            s.hRuns,
		"GET /api/run":             s.hRunGet,
		"DELETE /api/run":          s.hRunDelete,
		"POST /api/export/csv":     s.hExportCSV,
		"GET /api/solvers":         s.hSolvers,
	}
	for pattern, fn := range api {
		fn := fn
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			v, err := fn(w, r)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "missing": isMissing(err)})
				return
			}
			if v != nil {
				writeJSON(w, http.StatusOK, v)
			}
		})
	}
	mux.HandleFunc("GET /api/raw", s.hRaw)
	mux.HandleFunc("GET /", s.hStatic)
	return s.guard(mux)
}

func isMissing(err error) bool {
	var m *solver.ErrMissing
	return errors.As(err, &m)
}

// guard enforces loopback Host headers (DNS rebinding), the session token
// cookie, and a custom header on writes (cross-site form posts).
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := net.SplitHostPort(s.addr)
		host := r.Host
		if host != "127.0.0.1:"+port && host != "localhost:"+port {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		if tok := r.URL.Query().Get("token"); tok != "" && r.URL.Path == "/" {
			if subtle.ConstantTimeCompare([]byte(tok), []byte(s.Token)) == 1 {
				http.SetCookie(w, &http.Cookie{Name: "crimson_session", Value: s.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
		}
		c, err := r.Cookie("crimson_session")
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.Token)) != 1 {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "session expired: reopen Crimson from the link the crimson command printed"})
				return
			}
			if r.URL.Path == "/mark.svg" || r.URL.Path == "/favicon.svg" {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Crimson</title><body style="font:15px system-ui;background:#101216;color:#d8dbe2;display:grid;place-items:center;height:100vh;margin:0"><div><img src="/mark.svg" width="48" alt=""><p>This Crimson session needs its private link.<br>Open the address the <code>crimson</code> command printed in your terminal.</p></div>`)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Crimson") != "1" {
			http.Error(w, "missing X-Crimson header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if name == "favicon.svg" || name == "favicon.ico" {
		name = "mark.svg"
	}
	b, err := fs.ReadFile(s.Web, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := mime.TypeByExtension(filepath.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	if name == "index.html" {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	}
	w.Write(b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	_ = enc.Encode(v)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<20))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("bad request: %w", err)
	}
	return nil
}

func (s *Server) need() (*project.Project, error) {
	p := s.project()
	if p == nil {
		return nil, errors.New("no project is open")
	}
	return p, nil
}

// ---- state and projects ----

func (s *Server) recent() []string {
	var list []string
	b, err := os.ReadFile(s.recentF)
	if err == nil {
		_ = json.Unmarshal(b, &list)
	}
	out := []string{}
	for _, p := range list {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) remember(root string) {
	list := []string{root}
	for _, p := range s.recent() {
		if p != root && len(list) < 12 {
			list = append(list, p)
		}
	}
	_ = os.MkdirAll(filepath.Dir(s.recentF), 0o755)
	b, _ := json.MarshalIndent(list, "", " ")
	_ = os.WriteFile(s.recentF, b, 0o644)
}

func (s *Server) hState(w http.ResponseWriter, r *http.Request) (any, error) {
	p := s.project()
	home, _ := os.UserHomeDir()
	st := map[string]any{"version": s.Version, "project": p, "recent": s.recent(), "home": home, "examples": s.exampleNames()}
	if p != nil {
		st["solvers"] = solver.Detect(p.Root)
	} else {
		st["solvers"] = solver.Detect("")
	}
	if js := s.jobs.Running(); len(js) > 0 {
		st["job"] = js[0].ID
	}
	return st, nil
}

func (s *Server) hSolvers(w http.ResponseWriter, r *http.Request) (any, error) {
	root := ""
	if p := s.project(); p != nil {
		root = p.Root
	}
	return solver.Detect(root), nil
}

func expand(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

func (s *Server) busy() error {
	if len(s.jobs.Running()) > 0 {
		return errors.New("a run is in progress; cancel it first")
	}
	return nil
}

func (s *Server) hOpen(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Path string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.busy(); err != nil {
		return nil, err
	}
	if err := s.OpenProject(expand(req.Path)); err != nil {
		return nil, err
	}
	return s.project(), nil
}

func (s *Server) hCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Path, Name, Example string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.busy(); err != nil {
		return nil, err
	}
	dir := expand(req.Path)
	if dir == "" {
		return nil, errors.New("choose a folder for the project")
	}
	if !filepath.IsAbs(dir) {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, dir)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		if _, err := os.Stat(filepath.Join(dir, project.ManifestName)); err != nil && req.Example != "" {
			return nil, fmt.Errorf("%s already exists and is not empty", dir)
		}
	}
	if req.Example != "" {
		if err := s.copyExample(req.Example, dir); err != nil {
			return nil, err
		}
	}
	p, err := project.Create(dir, req.Name)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.proj = p
	s.mu.Unlock()
	s.remember(p.Root)
	return p, nil
}

func (s *Server) hAdopt(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	return p, p.Adopt()
}

func (s *Server) exampleNames() []string {
	out := []string{}
	if s.Examples == nil {
		return out
	}
	items, _ := fs.ReadDir(s.Examples, ".")
	for _, it := range items {
		if it.IsDir() {
			out = append(out, it.Name())
		}
	}
	return out
}

// copyExample copies an embedded example project into dir (never overwrites).
func (s *Server) copyExample(name, dir string) error {
	if s.Examples == nil || strings.ContainsAny(name, `/\.`) {
		return errors.New("unknown example")
	}
	sub, err := fs.Sub(s.Examples, name)
	if err != nil {
		return err
	}
	if _, err := fs.Stat(sub, "."); err != nil {
		return errors.New("unknown example")
	}
	return CopyFS(sub, dir)
}

// CopyFS copies a file tree into dir without overwriting existing files.
func CopyFS(src fs.FS, dir string) error {
	return fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if _, err := os.Stat(target); err == nil {
			return nil
		}
		b, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

// ---- files ----

func (s *Server) hTree(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	return p.Tree()
}

func (s *Server) hReadFile(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	rel := r.URL.Query().Get("path")
	text, err := p.ReadText(rel)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": rel, "kind": project.KindOf(rel), "text": text}, nil
}

func (s *Server) hWriteFile(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	var req struct{ Path, Text string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := p.WriteText(req.Path, req.Text); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "saved": time.Now().Format(time.RFC3339)}, nil
}

func (s *Server) hRaw(w http.ResponseWriter, r *http.Request) {
	p, err := s.need()
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	rel := r.URL.Query().Get("path")
	if project.KindOf(rel) != "image" {
		http.Error(w, "only images are served raw", 400)
		return
	}
	full, err := p.Resolve(rel, false)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Content-Type", mime.TypeByExtension(filepath.Ext(rel)))
	http.ServeFile(w, r, full)
}

var templates = map[string]string{
	"python": `"""New Crimson script.

Press Run (Ctrl+Enter). Variables you leave behind show up in the
Variables tab; crimson.plot() sends lines to the plot pane.
"""
import math
import crimson

t = [i * 0.01 for i in range(501)]
y = [math.exp(-t_i) * math.cos(2 * math.pi * 2 * t_i) for t_i in t]

crimson.plot(t, y, label="damped cosine", xlabel="time", xunit="s")
print(f"peak = {max(y):.3f}")
`,
	"scene": `{
  "format": "crimson-scene/1",
  "type": "mass-spring",
  "title": "Mass on a spring",
  "duration": 10,
  "dt": 0.01,
  "solver": "builtin",
  "masses": [
    { "name": "m1", "mass": 1, "x0": 0.1, "v0": 0 }
  ],
  "springs": [
    { "a": "wall", "b": "m1", "k": 40, "c": 0.8 }
  ],
  "sweep": { "param": "springs[0].c", "start": 0.4, "stop": 6, "count": 5 }
}
`,
	"circuit": `{
  "version": 1,
  "title": "RC low-pass",
  "duration": 0.005,
  "timeStep": 1e-6,
  "components": [
    { "ref": "V1", "kind": "V", "n1": "in", "n2": "0", "value": 5, "sourceMode": "step" },
    { "ref": "R1", "kind": "R", "n1": "in", "n2": "out", "value": 1000 },
    { "ref": "C1", "kind": "C", "n1": "out", "n2": "0", "value": 1e-6 }
  ]
}
`,
	"markdown": "# Notes\n",
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]*$`)

func (s *Server) hNewFile(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	var req struct{ Path, Template string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	base := path.Base(req.Path)
	if !safeName.MatchString(base) {
		return nil, errors.New("use letters, digits, spaces, dots, - or _ in file names")
	}
	full, err := p.Resolve(req.Path, true)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(full); err == nil {
		return nil, fmt.Errorf("%s already exists", req.Path)
	}
	if req.Template == "folder" {
		return map[string]any{"path": req.Path}, os.MkdirAll(full, 0o755)
	}
	if err := p.WriteText(req.Path, templates[req.Template]); err != nil {
		return nil, err
	}
	return map[string]any{"path": req.Path, "kind": project.KindOf(req.Path)}, nil
}

// ---- circuits and scenes ----

func (s *Server) hCircuitCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Text, Name string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	c, err := spice.Parse(req.Text, req.Name)
	if err != nil {
		return map[string]any{"error": err.Error()}, nil
	}
	nc, err := spice.Normalize(c)
	if err != nil {
		return map[string]any{"circuit": c, "error": err.Error()}, nil
	}
	net, _ := spice.Netlist(nc, "results.dat")
	return map[string]any{"circuit": c, "normalized": nc, "netlist": net, "nodes": spice.Nodes(nc)}, nil
}

func (s *Server) hCircuitImport(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	var req struct{ Path string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	text, err := p.ReadText(req.Path)
	if err != nil {
		return nil, err
	}
	c, err := spice.Parse(text, req.Path)
	if err != nil {
		return nil, err
	}
	if c.Title == "" {
		c.Title = strings.TrimSuffix(path.Base(req.Path), path.Ext(req.Path))
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	dest := strings.TrimSuffix(req.Path, path.Ext(req.Path)) + ".crimson-circuit.json"
	for i := 2; ; i++ {
		if full, err := p.Resolve(dest, true); err == nil {
			if _, err := os.Stat(full); errors.Is(err, os.ErrNotExist) {
				break
			}
		}
		dest = fmt.Sprintf("%s-%d.crimson-circuit.json", strings.TrimSuffix(req.Path, path.Ext(req.Path)), i)
	}
	return map[string]any{"path": dest}, p.WriteText(dest, string(b)+"\n")
}

func (s *Server) hSceneCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Text string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	sc, err := spring.Parse(req.Text)
	if err != nil {
		return map[string]any{"error": err.Error(), "scene": sc}, nil
	}
	return map[string]any{"scene": sc}, nil
}

// ---- runs ----

type sweepReq struct {
	Param string  `json:"param"`
	Start float64 `json:"start"`
	Stop  float64 `json:"stop"`
	Count int     `json:"count"`
}

func (s *Server) hRun(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	var req struct {
		Path  string    `json:"path"`
		Sweep *sweepReq `json:"sweep"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.busy(); err != nil {
		return nil, err
	}
	kind := project.KindOf(req.Path)
	text, err := p.ReadText(req.Path)
	if err != nil {
		return nil, err
	}
	store := runs.Store{Root: p.Root}
	var values []float64
	if req.Sweep != nil {
		if kind == "python" {
			return nil, errors.New("sweeps are for scenes and circuits")
		}
		if values, err = sweepValues(req.Sweep.Start, req.Sweep.Stop, req.Sweep.Count); err != nil {
			return nil, err
		}
	}
	// Validate up front so the user sees model errors before anything runs.
	// Missing solvers are reported here, before a run is recorded.
	switch kind {
	case "python":
		if _, _, err := solver.Python(p.Root); err != nil {
			return nil, err
		}
	case "scene":
		sc, err := spring.Parse(text)
		if err != nil {
			return nil, err
		}
		if sc.Solver == "scipy" {
			if _, _, err := solver.Python(p.Root); err != nil {
				return nil, err
			}
		}
	case "circuit", "netlist":
		if _, err := solver.Ngspice(); err != nil {
			return nil, err
		}
		c, err := spice.Parse(text, req.Path)
		if err != nil {
			return nil, err
		}
		if _, err := spice.Normalize(c); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%s files cannot be run", kind)
	}
	if req.Sweep != nil {
		if _, err := setParam([]byte(text), req.Sweep.Param, values[0]); err != nil {
			return nil, err
		}
	}

	job := s.jobs.Start(func(ctx context.Context, j *runs.Job) string {
		if values == nil {
			return s.runOne(ctx, j, p, store, kind, req.Path, text, "", nil)
		}
		group := runs.NewID()
		j.Logf("Sweep %s from %g to %g in %d runs", req.Sweep.Param, req.Sweep.Start, req.Sweep.Stop, len(values))
		final := "done"
		for i, v := range values {
			if ctx.Err() != nil {
				j.Logf("Sweep cancelled before run %d of %d", i+1, len(values))
				return "cancelled"
			}
			doc, err := setParam([]byte(text), req.Sweep.Param, v)
			if err != nil {
				j.Logf("error: %v", err)
				return "failed"
			}
			pt := &runs.SweepPoint{Param: req.Sweep.Param, Value: v, Index: i, Count: len(values)}
			st := s.runOne(ctx, j, p, store, kind, req.Path, string(doc), group, pt)
			if st == "cancelled" {
				return st
			}
			if st == "failed" {
				final = "failed"
			}
		}
		return final
	})
	return map[string]any{"job": job.ID}, nil
}

func baseTitle(rel string) string {
	b := path.Base(rel)
	for _, suf := range []string{".crimson-circuit.json", ".circuit.json", ".crimson-scene.json", ".scene.json"} {
		if strings.HasSuffix(b, suf) {
			return strings.TrimSuffix(b, suf)
		}
	}
	return b
}

// runOne executes and records a single run. It returns done/failed/cancelled.
func (s *Server) runOne(ctx context.Context, j *runs.Job, p *project.Project, store runs.Store, kind, rel, text, group string, pt *runs.SweepPoint) string {
	start := time.Now()
	rec := &runs.Run{ID: runs.NewID(), Source: rel, Status: "running", Started: start.UTC().Format(time.RFC3339Nano), Group: group, Sweep: pt, Signals: []runs.Signal{}}
	rec.Title = baseTitle(rel)
	if pt != nil {
		rec.Title = fmt.Sprintf("%s · %s=%s", rec.Title, shortParam(pt.Param), strconv.FormatFloat(pt.Value, 'g', 4, 64))
	}
	if err := store.Save(rec); err != nil {
		j.Logf("error: cannot write run history: %v", err)
		return "failed"
	}
	j.AddRun(rec.ID)
	logPath, _ := store.LogPath(rec.ID)
	logFile, _ := os.Create(logPath)
	var w io.Writer = j
	if logFile != nil {
		defer logFile.Close()
		w = io.MultiWriter(j, logFile)
	}
	runDir := filepath.Dir(logPath)
	var err error
	switch kind {
	case "python":
		rec.Tool = "python"
		_ = os.WriteFile(filepath.Join(runDir, "source.py"), []byte(text), 0o644)
		full, rerr := p.Resolve(rel, false)
		if rerr != nil {
			err = rerr
			break
		}
		var res *pyrun.Result
		res, err = pyrun.Run(ctx, p.Root, full, s.SolversDir, filepath.Join(runDir, ".tmp"), w)
		os.RemoveAll(filepath.Join(runDir, ".tmp"))
		if res != nil {
			rec.Signals = append(rec.Signals, res.Signals...)
			rec.Variables = res.Variables
			rec.Metadata = map[string]any{"python": res.Python, "exit_code": res.ExitCode}
			if err == nil && res.ExitCode != 0 {
				err = fmt.Errorf("script exited with code %d", res.ExitCode)
			}
		}
	case "scene":
		rec.Tool = "spring"
		sc, perr := spring.Parse(text)
		if perr != nil {
			err = perr
			break
		}
		var params map[string]any
		_ = json.Unmarshal([]byte(text), &params)
		rec.Params = params
		solverName := sc.Solver
		if solverName == "" {
			solverName = "builtin"
		}
		fmt.Fprintf(w, "Solving %s with the %s solver\n", rec.Title, solverName)
		var sigs []runs.Signal
		if solverName == "scipy" {
			sigs, err = spring.SolveSciPy(ctx, sc, filepath.Join(s.SolversDir, "spring_scipy.py"), p.Root, w)
		} else {
			sigs, err = spring.SolveBuiltin(ctx, sc)
		}
		rec.Signals = sigs
		rec.Metadata = map[string]any{"solver": solverName, "masses": len(sc.Masses), "springs": len(sc.Springs)}
	case "circuit", "netlist":
		rec.Tool = "circuit"
		c, perr := spice.Parse(text, rel)
		if perr != nil {
			err = perr
			break
		}
		var params map[string]any
		b, _ := json.Marshal(c)
		_ = json.Unmarshal(b, &params)
		rec.Params = params
		var meta map[string]any
		rec.Signals, meta, err = spice.Simulate(ctx, c, w)
		rec.Metadata = meta
	}
	if rec.Signals == nil {
		rec.Signals = []runs.Signal{}
	}
	rec.Finished = time.Now().UTC().Format(time.RFC3339Nano)
	rec.DurationMS = time.Since(start).Milliseconds()
	switch {
	case errors.Is(err, solver.ErrCanceled) || ctx.Err() != nil:
		rec.Status, rec.Error = "cancelled", "cancelled by you"
		fmt.Fprintf(w, "\nCancelled after %.1fs\n", time.Since(start).Seconds())
	case err != nil:
		rec.Status, rec.Error = "failed", err.Error()
		fmt.Fprintf(w, "\nerror: %s\n", err)
	default:
		rec.Status, rec.OK = "done", true
		fmt.Fprintf(w, "Finished in %.2fs, %d signal(s)\n", time.Since(start).Seconds(), len(rec.Signals))
	}
	if serr := store.Save(rec); serr != nil {
		j.Logf("error: cannot write run history: %v", serr)
	}
	return rec.Status
}

// shortParam names a swept parameter for titles: components[R1].value -> R1,
// masses[body].mass -> body.mass, springs[1].c stays as is.
func shortParam(p string) string {
	m := paramRe.FindStringSubmatch(p)
	if m == nil {
		return p
	}
	if _, err := strconv.Atoi(m[2]); err == nil {
		return p
	}
	if m[1] == "components" && m[3] == "value" {
		return m[2]
	}
	return m[2] + "." + m[3]
}

var paramRe = regexp.MustCompile(`^([A-Za-z_]+)\[([^\]]+)\]\.([A-Za-z0-9_]+)$`)

func (s *Server) hJob(w http.ResponseWriter, r *http.Request) (any, error) {
	j := s.jobs.Get(r.URL.Query().Get("id"))
	if j == nil {
		return nil, errors.New("no such job")
	}
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	st, chunk, next, ids := j.Snapshot(off)
	return map[string]any{"status": st, "output": chunk, "offset": next, "runs": ids}, nil
}

func (s *Server) hCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Job string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	j := s.jobs.Get(req.Job)
	if j == nil {
		return nil, errors.New("no such job")
	}
	j.Cancel()
	return map[string]any{"ok": true}, nil
}

func (s *Server) hRuns(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	return runs.Store{Root: p.Root}.List()
}

func (s *Server) hRunGet(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	store := runs.Store{Root: p.Root}
	id := r.URL.Query().Get("id")
	rec, err := store.Load(id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"run": rec}
	if lp, err := store.LogPath(id); err == nil {
		if b, err := os.ReadFile(lp); err == nil {
			if len(b) > 1<<20 {
				b = b[len(b)-1<<20:]
			}
			out["output"] = string(b)
		}
	}
	return out, nil
}

func (s *Server) hRunDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, runs.Store{Root: p.Root}.Delete(r.URL.Query().Get("id"))
}

// ---- export ----

type seriesRef struct {
	Run   string `json:"run_id"`
	Label string `json:"label"`
}

func (s *Server) hExportCSV(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.need()
	if err != nil {
		return nil, err
	}
	var req struct {
		Series []seriesRef `json:"series"`
		Name   string      `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Series) == 0 {
		return nil, errors.New("pick at least one signal to export")
	}
	store := runs.Store{Root: p.Root}
	cache := map[string]*runs.Run{}
	type col struct {
		name string
		sig  runs.Signal
	}
	var cols []col
	for _, ref := range req.Series {
		rec := cache[ref.Run]
		if rec == nil {
			if rec, err = store.Load(ref.Run); err != nil {
				return nil, err
			}
			cache[ref.Run] = rec
		}
		found := false
		for _, sg := range rec.Signals {
			if sg.Label == ref.Label {
				name := sg.Label
				if len(req.Series) > 1 && rec.Title != "" {
					name = rec.Title + " · " + sg.Label
				}
				if sg.Unit != "" {
					name += " [" + sg.Unit + "]"
				}
				cols = append(cols, col{name, sg})
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("run %s has no signal %q", ref.Run, ref.Label)
		}
	}
	shared := true
	for _, c := range cols[1:] {
		if !sameAxis(c.sig.Time, cols[0].sig.Time) {
			shared = false
			break
		}
	}
	var sb strings.Builder
	cw := csv.NewWriter(&sb)
	xname := func(sg runs.Signal) string {
		n := sg.XLabel
		if n == "" {
			n = "time"
		}
		if sg.XUnit != "" {
			n += " [" + sg.XUnit + "]"
		} else if n == "time" {
			n += " [s]"
		}
		return n
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', 10, 64) }
	if shared {
		head := []string{xname(cols[0].sig)}
		for _, c := range cols {
			head = append(head, c.name)
		}
		cw.Write(head)
		for i, t := range cols[0].sig.Time {
			row := []string{f(t)}
			for _, c := range cols {
				if i < len(c.sig.Values) {
					row = append(row, f(c.sig.Values[i]))
				} else {
					row = append(row, "")
				}
			}
			cw.Write(row)
		}
	} else {
		var head []string
		n := 0
		for _, c := range cols {
			head = append(head, c.name+" · "+xname(c.sig), c.name)
			if len(c.sig.Time) > n {
				n = len(c.sig.Time)
			}
		}
		cw.Write(head)
		for i := 0; i < n; i++ {
			var row []string
			for _, c := range cols {
				if i < len(c.sig.Time) && i < len(c.sig.Values) {
					row = append(row, f(c.sig.Time[i]), f(c.sig.Values[i]))
				} else {
					row = append(row, "", "")
				}
			}
			cw.Write(row)
		}
	}
	cw.Flush()
	name := strings.TrimSpace(req.Name)
	name = regexp.MustCompile(`[^A-Za-z0-9_.-]+`).ReplaceAllString(name, "-")
	name = strings.Trim(name, "-.")
	if name == "" {
		name = "export-" + time.Now().Format("20060102-150405")
	}
	name = strings.TrimSuffix(name, ".csv")
	dest := "exports/" + name + ".csv"
	for i := 2; ; i++ {
		full, err := p.Resolve(dest, true)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(full); errors.Is(err, os.ErrNotExist) {
			break
		}
		dest = fmt.Sprintf("exports/%s-%d.csv", name, i)
	}
	if err := p.WriteText(dest, sb.String()); err != nil {
		return nil, err
	}
	return map[string]any{"path": dest, "csv": sb.String(), "rows": strings.Count(sb.String(), "\n") - 1, "shared_axis": shared}, nil
}

func sameAxis(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > 1e-12*math.Max(1, math.Abs(a[i])) {
			return false
		}
	}
	return true
}
