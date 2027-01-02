// Package server is Crimson's HTTP API and web interface. The desktop
// window, a browser, the headless server and the Sol app all use this one
// handler; only how a caller is recognised differs.
//
//	POST /api/v1/actions/{name}   run an action; body is its JSON arguments
//	GET  /api/v1/events           live events (server-sent events)
//	GET  /api/v1/session          who you are and what this server allows
//	GET  /api/v1/files/{project}/{path...}       download a project file
//	GET  /api/v1/runs/{project}/{run}/{path...}  download a run's file
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/events"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/safepath"
)

// CSP is the page policy. It is the one Sol applies to apps, so the UI is
// written once for both: no inline scripts or styles, nothing from elsewhere.
const CSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; font-src 'self'; worker-src 'self' blob:; frame-ancestors 'self'; base-uri 'none'; form-action 'self'; object-src 'none'"

// fileCSP applies to files from projects: they are data and never script.
const fileCSP = "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:"

// Auth recognises the caller of a request.
type Auth interface {
	// Actor identifies the caller, or explains why the request is refused.
	Actor(r *http.Request) (jobs.Actor, error)
	// Handle may answer a request itself (sign-in) and report true.
	Handle(w http.ResponseWriter, r *http.Request) bool
}

// Mount adds an owner-only handler under /api/v1/<name>/.
type Mount struct {
	Name    string
	Handler http.Handler
}

// Options configure the server.
type Options struct {
	Core *actions.Core
	Web  fs.FS
	Auth Auth
	// Mounts serve the terminal and language servers, for the owner only.
	Mounts []Mount
	// Terminal says whether this caller may open a terminal. Nil means no.
	Terminal func(*http.Request) bool
	// Mode is "local", "server" or "sol".
	Mode string
}

// Server is the http.Handler.
type Server struct {
	o      Options
	static http.Handler
	mux    *http.ServeMux
}

// New builds the handler.
func New(o Options) *Server {
	s := &Server{o: o, static: &static{fsys: o.Web}, mux: http.NewServeMux()}
	s.mux.HandleFunc("POST /api/v1/actions/{name}", s.action)
	s.mux.HandleFunc("GET /api/v1/events", s.events)
	s.mux.HandleFunc("GET /api/v1/session", s.session)
	s.mux.HandleFunc("GET /api/v1/files/{project}/{path...}", s.projectFile)
	s.mux.HandleFunc("GET /api/v1/runs/{project}/{run}/{path...}", s.runFile)
	for _, m := range o.Mounts {
		s.mux.Handle("/api/v1/"+m.Name+"/", http.StripPrefix("/api/v1/"+m.Name, s.ownerOnly(m.Handler)))
	}
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, actions.Errorf("not_found", "no such path"))
	})
	s.mux.HandleFunc("/", s.page)
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", CSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if s.o.Auth.Handle(w, r) {
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") && !sameSite(r) {
		writeError(w, actions.Errorf("forbidden", "requests from other sites are refused"))
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/actions/") && acceptsGzip(r) {
		w = compressing{w}
	}
	s.mux.ServeHTTP(w, r)
}

// sameSite refuses cross-site requests from browsers. Programs that are not
// browsers send neither header and are identified by their token.
func sameSite(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		i := strings.Index(o, "://")
		if i < 0 || !strings.EqualFold(o[i+3:], r.Host) {
			// A proxy may change Host; trust the browser's own verdict then.
			if r.Header.Get("Sec-Fetch-Site") != "same-origin" {
				return false
			}
		}
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	}
	return false
}

func (s *Server) actor(w http.ResponseWriter, r *http.Request) (jobs.Actor, bool) {
	a, err := s.o.Auth.Actor(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		code := http.StatusUnauthorized
		var e *actions.Error
		if errors.As(err, &e) && e.Code == "forbidden" {
			code = http.StatusForbidden
		}
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "unauthorized", "message": err.Error()}})
		return a, false
	}
	return a, true
}

func (s *Server) ownerOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.actor(w, r)
		if !ok {
			return
		}
		if !a.IsPerson() {
			writeError(w, actions.Errorf("forbidden", "this is for the owner only"))
			return
		}
		h.ServeHTTP(w, r)
	})
}

// Status maps an error code to an HTTP status.
func Status(code string) int {
	switch code {
	case "not_found":
		return http.StatusNotFound
	case "forbidden":
		return http.StatusForbidden
	case "unavailable":
		return http.StatusServiceUnavailable
	case "conflict":
		return http.StatusConflict
	case "internal":
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest
}

func writeError(w http.ResponseWriter, err error) {
	code := actions.Code(err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(Status(code))
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		writeError(w, actions.Errorf("internal", "could not encode the result: %v", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	// Results with plot data are large and repetitive.
	if _, ok := w.(compressing); ok && len(b) > 4<<10 {
		b = compress(b)
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
	}
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	// A content type of JSON cannot be sent cross-site without a preflight.
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, _ := mime.ParseMediaType(ct); mt != "application/json" {
			writeError(w, actions.Errorf("bad_request", "send application/json"))
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 12<<20))
	if err != nil {
		writeError(w, actions.Errorf("bad_request", "the request is too large"))
		return
	}
	out, err := s.o.Core.Dispatch(r.Context(), actor, r.PathValue("name"), body)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if _, waiting := out.(*actions.Pending); waiting {
		status = http.StatusAccepted
	}
	writeJSON(w, status, map[string]any{"result": out})
}

// Session describes the caller and server.
type Session struct {
	Actor    jobs.Actor `json:"actor"`
	Version  string     `json:"version"`
	Mode     string     `json:"mode"`
	Terminal bool       `json:"terminal"`
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	a, ok := s.actor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, Session{Actor: a, Version: s.o.Core.Version, Mode: s.o.Mode, Terminal: a.IsPerson() && s.o.Terminal != nil && s.o.Terminal(r)})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	since, _ := strconv.ParseUint(r.Header.Get("Last-Event-ID"), 10, 64)
	if since == 0 {
		since, _ = strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	}
	rc := http.NewResponseController(w)
	sub, backlog := s.o.Core.Hub.Subscribe(since)
	defer sub.Cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	_ = rc.SetWriteDeadline(time.Time{})
	// An agent's token can be revoked while its stream is open.
	known := func() bool {
		if actor.IsPerson() {
			return true
		}
		a, err := s.o.Auth.Actor(r)
		return err == nil && a == actor
	}
	send := func(e events.Event) bool {
		if !known() {
			return false
		}
		e, ok := s.o.Core.EventFor(actor, e)
		if !ok {
			return true
		}
		b, err := json.Marshal(e)
		if err != nil {
			return true
		}
		_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Type, b)
		return err == nil
	}
	fmt.Fprint(w, "retry: 2000\n\n")
	for _, e := range backlog {
		if !send(e) {
			return
		}
	}
	if err := rc.Flush(); err != nil {
		return
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e, ok := <-sub.C:
			if !ok { // fell behind: the client reconnects and catches up
				return
			}
			if !send(e) {
				return
			}
			for n := len(sub.C); n > 0; n-- {
				if e, ok = <-sub.C; ok && !send(e) {
					return
				}
			}
		case <-ping.C:
			if !known() {
				return
			}
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

var servedTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".svg": "image/svg+xml", ".html": "text/html; charset=utf-8", ".pdf": "application/pdf"}

func serveFile(w http.ResponseWriter, r *http.Request, root, name string) {
	f, info, err := safepath.OpenIn(root, name)
	if err != nil {
		writeError(w, actions.Errorf("not_found", "there is no such file"))
		return
	}
	defer f.Close()
	// Only types that a page cannot use as script or style: the interface's own
	// policy trusts this origin.
	ctype, inline := "application/octet-stream", false
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".html", ".pdf":
		ctype, inline = servedTypes[ext], true
	case ".txt", ".log", ".csv", ".json", ".md", ".inp", ".cir", ".geo", ".scad", ".py", ".m", ".jl", ".mo", ".dat", ".frd", ".msh", ".stl", ".sif", ".toml", ".yaml":
		ctype, inline = "text/plain; charset=utf-8", true
	}
	if r.URL.Query().Get("download") != "" {
		inline = false
	}
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": path.Base(name)}))
	if !strings.EqualFold(path.Ext(name), ".pdf") {
		w.Header().Set("Content-Security-Policy", fileCSP)
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func (s *Server) projectFile(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	p, err := s.o.Core.ProjectFor(actor, r.PathValue("project"))
	if err != nil {
		writeError(w, err)
		return
	}
	serveFile(w, r, p.Root, r.PathValue("path"))
}

func (s *Server) runFile(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	p, err := s.o.Core.ProjectFor(actor, r.PathValue("project"))
	if err != nil {
		writeError(w, err)
		return
	}
	root, name, err := actions.ArtifactPath(p, r.PathValue("run"), r.PathValue("path"))
	if err != nil {
		writeError(w, actions.Errorf("not_found", "%v", err))
		return
	}
	serveFile(w, r, root, name)
}

// page serves the web UI. The API lives under /api/, everything else is a
// static file of the interface.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, actions.Errorf("not_found", "no such path"))
		return
	}
	// Let the browser keep the files and ask whether they changed.
	w.Header().Set("Cache-Control", "no-cache")
	s.static.ServeHTTP(w, r)
}
