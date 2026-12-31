// Package terminal offers shells inside a project over plain HTTP: output as
// server-sent events, input as POST requests.
//
//	POST open {project,cols,rows}   {"id"}
//	GET  {id}/stream                events data (base64) and exit {"code"}
//	POST {id}/input {data}          base64 bytes
//	POST {id}/resize {cols,rows}
//	POST {id}/close
//
// A shell sees the project (writable), system programs (read-only) and a
// private HOME. It has no network, none of Crimson's environment and no access
// to Crimson's own state. What is typed and printed is kept only in a bounded
// memory buffer and never logged.
package terminal

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/pty"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/webio"
	"github.com/apv022/crimson/internal/workspace"
)

// Limits bound what terminals may use.
type Limits struct {
	Sessions int           // open at once
	Buffer   int           // bytes of output kept per session
	Idle     time.Duration // closed after this long with no viewer and no input
	Input    int           // bytes in one input request
}

// DefaultLimits are used for zero fields.
var DefaultLimits = Limits{Sessions: 8, Buffer: 256 << 10, Idle: 30 * time.Minute, Input: 256 << 10}

const inputTimeout = 5 * time.Second

// Service owns the open terminals. It is an http.Handler.
type Service struct {
	core   *actions.Core
	remote bool // reached through Sol, so from other devices
	lim    Limits
	mux    *http.ServeMux
	done   chan struct{}

	mu       sync.Mutex
	sessions map[string]*session
	opening  int
	closed   bool
}

// New starts the service. remote means every request comes through Sol.
func New(core *actions.Core, remote bool, lim Limits) *Service {
	if lim.Sessions <= 0 {
		lim.Sessions = DefaultLimits.Sessions
	}
	if lim.Buffer <= 0 {
		lim.Buffer = DefaultLimits.Buffer
	}
	if lim.Idle <= 0 {
		lim.Idle = DefaultLimits.Idle
	}
	if lim.Input <= 0 {
		lim.Input = DefaultLimits.Input
	}
	s := &Service{core: core, remote: remote, lim: lim, mux: http.NewServeMux(), done: make(chan struct{}), sessions: map[string]*session{}}
	s.mux.HandleFunc("POST /open", s.open)
	s.mux.HandleFunc("GET /{id}/stream", s.with(s.stream))
	s.mux.HandleFunc("POST /{id}/input", s.with(s.input))
	s.mux.HandleFunc("POST /{id}/resize", s.with(s.resize))
	s.mux.HandleFunc("POST /{id}/close", s.with(s.end))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		webio.Error(w, actions.Errorf("not_found", "no such path"))
	})
	go s.reap()
	return s
}

// Available reports whether a shell could be opened by the usual caller.
func (s *Service) Available() bool {
	if _, err := s.core.Sandbox.Isolated(); err != nil {
		return false
	}
	return !s.remote || s.core.Workspace.Settings().RemoteTerminal
}

func (s *Service) allowed(r *http.Request) error {
	remote := s.remote
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && !remote {
		ip := net.ParseIP(host)
		remote = ip == nil || !ip.IsLoopback()
	}
	if remote && !s.core.Workspace.Settings().RemoteTerminal {
		return actions.Errorf("forbidden", "the terminal is switched off for other devices (setting remoteTerminal)")
	}
	return nil
}

// ServeHTTP implements http.Handler. The server lets only the owner through.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := s.allowed(r); err != nil {
		webio.Error(w, err)
		return
	}
	s.mux.ServeHTTP(w, r)
}

type session struct {
	id      string
	project string
	cmd     *exec.Cmd
	pty     *os.File
	buf     *ring
	exited  chan struct{}
	code    int

	inMu sync.Mutex // one writer at a time keeps input in order

	mu      sync.Mutex
	viewers int
	active  time.Time
}

func (t *session) touch(viewers int) {
	t.mu.Lock()
	t.viewers += viewers
	t.active = time.Now()
	t.mu.Unlock()
}

func (t *session) idle(d time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.viewers == 0 && time.Since(t.active) > d
}

func (t *session) kill() {
	select {
	case <-t.exited:
	default:
		sandbox.KillTree(t.cmd.Process.Pid)
	}
}

func size(cols, rows int) (int, int, error) {
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	if cols < 2 || cols > 1000 || rows < 1 || rows > 1000 {
		return 0, 0, actions.Errorf("bad_request", "cols must be 2 to 1000 and rows 1 to 1000")
	}
	return cols, rows, nil
}

func (s *Service) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project    string
		Cols, Rows int
	}
	if err := webio.Decode(w, r, 64<<10, &in); err != nil {
		webio.Error(w, err)
		return
	}
	cols, rows, err := size(in.Cols, in.Rows)
	if err != nil {
		webio.Error(w, err)
		return
	}
	p, _, err := s.core.Workspace.Project(in.Project)
	if err != nil {
		webio.Error(w, actions.Errorf("not_found", "%v", err))
		return
	}
	s.mu.Lock()
	full, closed := len(s.sessions)+s.opening >= s.lim.Sessions, s.closed
	if !full && !closed {
		s.opening++
	}
	s.mu.Unlock()
	if closed {
		webio.Error(w, actions.Errorf("unavailable", "Crimson is shutting down"))
		return
	}
	if full {
		webio.Error(w, actions.Errorf("conflict", "%d terminals are open already; close one first", s.lim.Sessions))
		return
	}
	t, err := s.start(p, cols, rows)
	s.mu.Lock()
	s.opening--
	if err == nil {
		s.sessions[t.id] = t
		closed = s.closed
	}
	s.mu.Unlock()
	if err != nil {
		webio.Error(w, actions.Errorf("unavailable", "could not start a shell: %v", err))
		return
	}
	if closed {
		t.kill()
	}
	s.core.Workspace.Record(workspace.Activity{Actor: "person owner", Action: "terminal_open", Project: p.ID, Summary: "opened a terminal"})
	webio.JSON(w, map[string]string{"id": t.id})
}

func shell() string {
	if _, err := os.Stat("/bin/bash"); err == nil {
		return "/bin/bash"
	}
	return "/bin/sh"
}

// Home is a project's private home folder, kept in Crimson's own state so
// that shell history and tool caches never land in the project.
func Home(core *actions.Core, p *project.Project) (string, error) {
	dir := filepath.Join(core.Workspace.Dir, "homes", p.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return project.Canonical(dir)
}

// protected are the Git files that could make the owner's own Git run a
// program later. Links are left out: binding one would expose its target.
func protected(root string) []string {
	var out []string
	for _, rel := range []string{".git/config", ".git/hooks"} {
		if p, err := safepath.Resolve(root, rel, false); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) start(p *project.Project, cols, rows int) (*session, error) {
	home, err := Home(s.core, p)
	if err != nil {
		return nil, err
	}
	var dirs []string
	if t, err := s.core.Tools.Find("go"); err == nil {
		dirs = append(dirs, filepath.Dir(t.Path))
	}
	cmd, err := s.core.Sandbox.Interactive(sandbox.Interactive{Path: shell(), Args: []string{"-i"}, Dir: p.Root, Home: home, Writable: true,
		Protect: protected(p.Root), Hide: []string{filepath.Dir(filepath.Dir(home))}, PathDirs: dirs,
		Env: []string{"TERM=xterm-256color", "COLORTERM=truecolor", "CRIMSON_PROJECT=" + p.ID, "GOTOOLCHAIN=local", "GOPROXY=off"}})
	if err != nil {
		return nil, err
	}
	control, tty, err := pty.Open()
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	if err := pty.Resize(control, cols, rows); err != nil {
		control.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = pty.Attr()
	exit, err := sandbox.StartInteractive(cmd)
	if err != nil {
		control.Close()
		return nil, err
	}
	t := &session{id: webio.NewID(), project: p.ID, cmd: cmd, pty: control, buf: newRing(s.lim.Buffer), exited: make(chan struct{}), active: time.Now()}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		b := make([]byte, 32<<10)
		for {
			n, err := control.Read(b)
			if n > 0 {
				t.buf.write(b[:n])
			}
			if err != nil { // EIO once every process has let go of the terminal
				return
			}
		}
	}()
	go func() {
		t.code = <-exit
		select {
		case <-drained:
		case <-time.After(time.Second):
		}
		control.Close()
		close(t.exited)
		t.buf.close()
		// Leave the last output readable for a moment, then forget it.
		select {
		case <-time.After(time.Minute):
		case <-s.done:
		}
		s.forget(t)
	}()
	return t, nil
}

func (s *Service) forget(t *session) {
	s.mu.Lock()
	delete(s.sessions, t.id)
	s.mu.Unlock()
}

func (s *Service) reap() {
	tick := time.NewTicker(max(10*time.Millisecond, min(s.lim.Idle/4, 30*time.Second)))
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
		}
		s.mu.Lock()
		for _, t := range s.sessions {
			if t.idle(s.lim.Idle) {
				t.kill()
			}
		}
		s.mu.Unlock()
	}
}

// Close ends every terminal.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	var all []*session
	for _, t := range s.sessions {
		all = append(all, t)
	}
	s.mu.Unlock()
	close(s.done)
	for _, t := range all {
		t.kill()
	}
	for _, t := range all {
		select {
		case <-t.exited:
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Service) with(fn func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		t := s.sessions[r.PathValue("id")]
		s.mu.Unlock()
		if t == nil {
			webio.Error(w, actions.Errorf("not_found", "that terminal has ended"))
			return
		}
		fn(w, r, t)
	}
}

// stream sends output from the point the client names with Last-Event-ID (the
// id of an event is the offset after it), or else everything still buffered.
func (s *Service) stream(w http.ResponseWriter, r *http.Request, t *session) {
	from, _ := strconv.ParseUint(r.Header.Get("Last-Event-ID"), 10, 64)
	t.touch(1)
	defer t.touch(-1)
	ev := webio.Stream(w)
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		data, next, more, ended := t.buf.read(from, 32<<10)
		if len(data) > 0 {
			if err := ev.Send(next, "data", []byte(base64.StdEncoding.EncodeToString(data))); err != nil {
				return
			}
			if err := ev.Flush(); err != nil {
				return
			}
			from = next
			continue
		}
		if ended {
			_ = ev.Send(next, "exit", fmt.Appendf(nil, `{"code":%d}`, t.code))
			_ = ev.Flush()
			return
		}
		select {
		case <-more:
		case <-ping.C:
			if ev.Ping() != nil {
				return
			}
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		}
	}
}

func (s *Service) input(w http.ResponseWriter, r *http.Request, t *session) {
	var in struct{ Data []byte }
	if err := webio.Decode(w, r, int64(s.lim.Input)*4/3+1024, &in); err != nil {
		webio.Error(w, err)
		return
	}
	if len(in.Data) > s.lim.Input {
		webio.Error(w, actions.Errorf("bad_request", "send at most %d bytes at once", s.lim.Input))
		return
	}
	t.touch(0)
	t.inMu.Lock()
	defer t.inMu.Unlock()
	_ = t.pty.SetWriteDeadline(time.Now().Add(inputTimeout))
	n, err := t.pty.Write(in.Data)
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		webio.Error(w, actions.Errorf("conflict", "the program is not reading its input (%d of %d bytes sent)", n, len(in.Data)))
	case err != nil:
		webio.Error(w, actions.Errorf("not_found", "that terminal has ended"))
	default:
		webio.JSON(w, struct{}{})
	}
}

func (s *Service) resize(w http.ResponseWriter, r *http.Request, t *session) {
	var in struct{ Cols, Rows int }
	err := webio.Decode(w, r, 4<<10, &in)
	if err == nil {
		in.Cols, in.Rows, err = size(in.Cols, in.Rows)
	}
	if err == nil {
		if e := pty.Resize(t.pty, in.Cols, in.Rows); e != nil {
			err = actions.Errorf("not_found", "that terminal has ended")
		}
	}
	if err != nil {
		webio.Error(w, err)
		return
	}
	webio.JSON(w, struct{}{})
}

func (s *Service) end(w http.ResponseWriter, _ *http.Request, t *session) {
	t.kill()
	select {
	case <-t.exited:
	case <-time.After(3 * time.Second):
	}
	s.forget(t)
	webio.JSON(w, struct{}{})
}
