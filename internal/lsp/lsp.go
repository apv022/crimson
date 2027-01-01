// Package lsp connects the editor to language servers over plain HTTP: the
// server's messages as server-sent events, the editor's as POST requests.
//
//	POST open {project,language,trust?}   {"id","root"}
//	GET  {id}/stream                      events message (one JSON-RPC message), exit
//	POST {id}/send                        one JSON-RPC message
//	POST {id}/close
//
// A language server sees the project read-only, a private HOME and no
// network. Edits it proposes reach files only through the editor.
package lsp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/webio"
	"github.com/apv022/crimson/internal/workspace"
)

// Limits bound what language servers may use.
type Limits struct {
	Sessions int           // servers running at once
	Backlog  int           // bytes of messages kept for a client that is away
	Idle     time.Duration // stopped after this long with no client
}

// DefaultLimits are used for zero fields.
var DefaultLimits = Limits{Sessions: 6, Backlog: 32 << 20, Idle: 10 * time.Minute}

const sendTimeout = 10 * time.Second

// Service owns the running servers. It is an http.Handler.
type Service struct {
	core *actions.Core
	lim  Limits
	mux  *http.ServeMux
	done chan struct{}

	mu       sync.Mutex
	sessions map[string]*session
	opening  int
	closed   bool
}

// New starts the service.
func New(core *actions.Core, lim Limits) *Service {
	if lim.Sessions <= 0 {
		lim.Sessions = DefaultLimits.Sessions
	}
	if lim.Backlog <= 0 {
		lim.Backlog = DefaultLimits.Backlog
	}
	if lim.Idle <= 0 {
		lim.Idle = DefaultLimits.Idle
	}
	s := &Service{core: core, lim: lim, mux: http.NewServeMux(), done: make(chan struct{}), sessions: map[string]*session{}}
	s.mux.HandleFunc("POST /open", s.open)
	s.mux.HandleFunc("GET /{id}/stream", s.with(s.stream))
	s.mux.HandleFunc("POST /{id}/send", s.with(s.send))
	s.mux.HandleFunc("POST /{id}/close", s.with(s.end))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		webio.Error(w, actions.Errorf("not_found", "no such path"))
	})
	go s.reap()
	return s
}

// ServeHTTP implements http.Handler. The server lets only the owner through.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

type message struct {
	seq  uint64
	body []byte
}

type session struct {
	id     string
	root   string
	cmd    *exec.Cmd
	stdin  *os.File
	exited chan struct{}
	code   int

	sendMu sync.Mutex

	mu      sync.Mutex
	queue   []message
	bytes   int
	limit   int
	last    uint64
	more    chan struct{}
	ended   bool
	viewers int
	active  time.Time
}

func (l *session) push(body []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last++
	l.queue = append(l.queue, message{l.last, body})
	l.bytes += len(body)
	for l.bytes > l.limit && len(l.queue) > 1 {
		l.bytes -= len(l.queue[0].body)
		l.queue[0].body = nil
		l.queue = l.queue[1:]
	}
	l.wake()
}

func (l *session) wake() {
	close(l.more)
	l.more = make(chan struct{})
}

// after returns the next message after seq. lost means some were dropped.
func (l *session) after(seq uint64) (m message, ok, lost bool, more <-chan struct{}, ended bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.queue) > 0 && seq < l.last {
		first := l.queue[0].seq
		if seq+1 < first {
			return message{}, false, true, l.more, l.ended
		}
		return l.queue[seq+1-first], true, false, l.more, l.ended
	}
	return message{}, false, false, l.more, l.ended
}

func (l *session) touch(viewers int) {
	l.mu.Lock()
	l.viewers += viewers
	l.active = time.Now()
	l.mu.Unlock()
}

func (l *session) idle(d time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.viewers == 0 && time.Since(l.active) > d
}

func (l *session) kill() {
	select {
	case <-l.exited:
	default:
		sandbox.KillTree(l.cmd.Process.Pid)
	}
}

func (s *Service) open(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Project, Language string
		Trust             bool
	}
	if err := webio.Decode(w, r, 64<<10, &in); err != nil {
		webio.Error(w, err)
		return
	}
	sp, ok := specs[in.Language]
	if !ok {
		var known []string
		for k := range specs {
			known = append(known, k)
		}
		slices.Sort(known)
		webio.Error(w, actions.Errorf("bad_request", "there is no language server for %q (known: %s)", in.Language, strings.Join(known, ", ")))
		return
	}
	p, _, err := s.core.Workspace.Project(in.Project)
	if err != nil {
		webio.Error(w, actions.Errorf("not_found", "%v", err))
		return
	}
	if sp.trust != "" && !in.Trust {
		webio.Error(w, actions.Errorf("forbidden", "%s (send \"trust\": true)", sp.trust))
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
		webio.Error(w, actions.Errorf("conflict", "%d language servers are running already", s.lim.Sessions))
		return
	}
	l, err := s.start(p, sp)
	s.mu.Lock()
	s.opening--
	if err == nil {
		s.sessions[l.id] = l
		closed = s.closed
	}
	s.mu.Unlock()
	if err != nil {
		webio.Error(w, &actions.Error{Code: "unavailable", Msg: err.Error()})
		return
	}
	if closed {
		l.kill()
	}
	if sp.trust != "" {
		s.core.Workspace.Record(workspace.Activity{Actor: "person owner", Action: "lsp_open", Project: p.ID, Summary: "trusted the project for its " + sp.language + " language server"})
	}
	webio.JSON(w, map[string]string{"id": l.id, "root": fileURI(p.Root)})
}

func (s *Service) start(p *project.Project, sp spec) (*session, error) {
	t, err := sp.find(s.core.Tools)
	if err != nil {
		return nil, err
	}
	home := filepath.Join(s.core.Workspace.Dir, "lsp", p.ID, sp.language)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	if home, err = project.Canonical(home); err != nil {
		return nil, err
	}
	i := sandbox.Interactive{Path: t.Path, Args: sp.args, Dir: p.Root, Home: home, Env: slices.Clone(t.Env),
		ReadOnly: append(slices.Clone(t.ReadOnly), sp.readOnly()...), PathDirs: []string{filepath.Dir(t.Path)}}
	if state, err := project.Canonical(s.core.Workspace.Dir); err == nil {
		i.Hide = []string{state}
	}
	if sp.env != nil {
		i.Env = append(i.Env, sp.env(home)...)
	}
	for _, id := range sp.also {
		if x, err := s.core.Tools.Find(id); err == nil {
			i.PathDirs = append(i.PathDirs, filepath.Dir(x.Path))
			i.ReadOnly = append(i.ReadOnly, x.Path)
		}
	}
	cmd, err := s.core.Sandbox.Interactive(i)
	if err != nil {
		return nil, err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout = inR, outW // its log (stderr) can hold file contents: discarded
	exit, err := sandbox.StartInteractive(cmd)
	inR.Close()
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return nil, err
	}
	l := &session{id: webio.NewID(), root: p.Root, cmd: cmd, stdin: inW, exited: make(chan struct{}), more: make(chan struct{}),
		limit: s.lim.Backlog, active: time.Now()}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		defer outR.Close()
		rd := bufio.NewReaderSize(outR, 64<<10)
		for {
			body, err := readMessage(rd)
			if err != nil {
				if !errors.Is(err, io.EOF) {
					l.kill() // out of step with the framing: nothing after this can be trusted
				}
				return
			}
			l.push(oneLine(body))
		}
	}()
	go func() {
		l.code = <-exit
		select {
		case <-drained:
		case <-time.After(time.Second):
		}
		inW.Close()
		close(l.exited)
		l.mu.Lock()
		l.ended = true
		l.wake()
		l.mu.Unlock()
		select {
		case <-time.After(time.Minute):
		case <-s.done:
		}
		s.forget(l)
	}()
	return l, nil
}

// oneLine removes line breaks between JSON tokens (inside strings JSON always
// escapes them), since an event's data is one line.
func oneLine(b []byte) []byte {
	out := b[:0]
	for _, c := range b {
		if c != '\n' && c != '\r' {
			out = append(out, c)
		}
	}
	return out
}

func (s *Service) forget(l *session) {
	s.mu.Lock()
	delete(s.sessions, l.id)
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
		for _, l := range s.sessions {
			if l.idle(s.lim.Idle) {
				l.kill()
			}
		}
		s.mu.Unlock()
	}
}

// Close stops every server.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	var all []*session
	for _, l := range s.sessions {
		all = append(all, l)
	}
	s.mu.Unlock()
	close(s.done)
	for _, l := range all {
		l.kill()
	}
	for _, l := range all {
		select {
		case <-l.exited:
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Service) with(fn func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		l := s.sessions[r.PathValue("id")]
		s.mu.Unlock()
		if l == nil {
			webio.Error(w, actions.Errorf("not_found", "that language server has stopped"))
			return
		}
		fn(w, r, l)
	}
}

func (s *Service) stream(w http.ResponseWriter, r *http.Request, l *session) {
	seq, _ := strconv.ParseUint(r.Header.Get("Last-Event-ID"), 10, 64)
	l.touch(1)
	defer l.touch(-1)
	ev := webio.Stream(w)
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		m, ok, lost, more, ended := l.after(seq)
		switch {
		case ok:
			if ev.Send(m.seq, "message", m.body) != nil || ev.Flush() != nil {
				return
			}
			seq = m.seq
			continue
		case lost:
			// A protocol with missing answers cannot go on: start afresh.
			l.kill()
			_ = ev.Send(seq, "exit", []byte(`{"code":-1,"reason":"the editor fell too far behind; open the language server again"}`))
			_ = ev.Flush()
			return
		case ended:
			_ = ev.Send(seq, "exit", fmt.Appendf(nil, `{"code":%d}`, l.code))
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

func (s *Service) send(w http.ResponseWriter, r *http.Request, l *session) {
	body, err := webio.Body(w, r, maxMessage)
	if err == nil {
		body, err = confine(l.root, body)
	}
	if err != nil {
		webio.Error(w, err)
		return
	}
	l.touch(0)
	l.sendMu.Lock()
	defer l.sendMu.Unlock()
	_ = l.stdin.SetWriteDeadline(time.Now().Add(sendTimeout))
	if err := writeMessage(l.stdin, body); err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			l.kill() // half a message may have been written
			webio.Error(w, actions.Errorf("unavailable", "the language server stopped reading and was closed"))
			return
		}
		webio.Error(w, actions.Errorf("not_found", "that language server has stopped"))
		return
	}
	webio.JSON(w, struct{}{})
}

func (s *Service) end(w http.ResponseWriter, _ *http.Request, l *session) {
	l.kill()
	select {
	case <-l.exited:
	case <-time.After(3 * time.Second):
	}
	s.forget(l)
	webio.JSON(w, struct{}{})
}
