// Package kernel keeps persistent language sessions (Python, Octave, Julia)
// per project: variables stay between calls until the session is reset.
// Language adapters register themselves from init.
package kernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

// Variable summarizes one name in a session.
type Variable struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Shape   string `json:"shape,omitempty"`
	Summary string `json:"summary"`
}

// Reply is the outcome of one cell.
type Reply struct {
	Stdout    string     `json:"stdout,omitempty"`
	Error     string     `json:"error,omitempty"`
	Variables []Variable `json:"variables,omitempty"`
	Views     []op.View  `json:"views,omitempty"`
	Seconds   float64    `json:"seconds"`
}

// Start describes where a session runs. Scratch is a private writable folder
// for helper files; Project is the folder code may read and write (its
// working directory).
type Start struct {
	Project string
	Scratch string
	Tools   *tools.Registry
	Sandbox *sandbox.Runner
}

// Language starts sessions of one language.
type Language interface {
	ID() string    // "python"
	Title() string // "Python"
	Available(reg *tools.Registry) error
	Start(ctx context.Context, s Start) (Session, error)
}

// Session is one running interpreter.
type Session interface {
	Exec(ctx context.Context, code string) (*Reply, error)
	// Interrupt stops the running cell but keeps variables where possible.
	Interrupt() error
	Close() error
	// Alive reports whether the interpreter is still running.
	Alive() bool
}

var (
	lmu   sync.RWMutex
	langs = map[string]Language{}
)

// Register adds a language.
func Register(l Language) {
	lmu.Lock()
	defer lmu.Unlock()
	langs[l.ID()] = l
}

// Languages lists them sorted by id.
func Languages() []Language {
	lmu.RLock()
	defer lmu.RUnlock()
	out := make([]Language, 0, len(langs))
	for _, l := range langs {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func language(id string) (Language, error) {
	lmu.RLock()
	defer lmu.RUnlock()
	l, ok := langs[id]
	if !ok {
		return nil, fmt.Errorf("there is no %q kernel", id)
	}
	return l, nil
}

const (
	idleTimeout = 30 * time.Minute
	cellTimeout = 10 * time.Minute
	maxSessions = 8
)

type slot struct {
	mu      sync.Mutex
	s       Session
	used    time.Time
	busy    bool
	scratch string
}

// Manager owns the sessions.
type Manager struct {
	Tools   *tools.Registry
	Sandbox *sandbox.Runner

	mu    sync.Mutex
	slots map[string]*slot
	done  chan struct{}
}

// NewManager starts the idle reaper.
func NewManager(reg *tools.Registry, sb *sandbox.Runner) *Manager {
	m := &Manager{Tools: reg, Sandbox: sb, slots: map[string]*slot{}, done: make(chan struct{})}
	go m.reap()
	return m
}

func (m *Manager) reap() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-t.C:
		}
		m.mu.Lock()
		for k, s := range m.slots {
			if !s.busy && time.Since(s.used) > idleTimeout {
				delete(m.slots, k)
				go s.close()
			}
		}
		m.mu.Unlock()
	}
}

func (s *slot) close() {
	if s.s != nil {
		_ = s.s.Close()
	}
	if s.scratch != "" {
		_ = os.RemoveAll(s.scratch)
	}
}

func key(p *project.Project, lang string) string { return p.ID + "/" + lang }

// Exec runs one cell in the project's session, starting it if needed.
func (m *Manager) Exec(ctx context.Context, p *project.Project, lang, code string) (*Reply, error) {
	l, err := language(lang)
	if err != nil {
		return nil, err
	}
	if err := l.Available(m.Tools); err != nil {
		return nil, err
	}
	if err := m.Sandbox.Allow(ctx); err != nil { // also for a session that is already open
		return nil, err
	}
	m.mu.Lock()
	k := key(p, lang)
	s := m.slots[k]
	if s == nil {
		if len(m.slots) >= maxSessions {
			m.mu.Unlock()
			return nil, errors.New("too many kernels are open; reset one first")
		}
		s = &slot{}
		m.slots[k] = s
	}
	s.busy, s.used = true, time.Now()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		s.busy, s.used = false, time.Now()
		m.mu.Unlock()
	}()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.s == nil || !s.s.Alive() {
		s.close()
		scratch, err := os.MkdirTemp("", "crimson-kernel-*")
		if err != nil {
			return nil, err
		}
		s.scratch = scratch
		if err := os.MkdirAll(filepath.Join(scratch, "tmp"), 0o700); err != nil {
			return nil, err
		}
		sess, err := l.Start(context.WithoutCancel(ctx), Start{Project: p.Root, Scratch: scratch, Tools: m.Tools, Sandbox: m.Sandbox})
		if err != nil {
			return nil, err
		}
		s.s = sess
	}
	cctx, cancel := context.WithTimeout(ctx, cellTimeout)
	defer cancel()
	start := time.Now()
	r, err := s.s.Exec(cctx, code)
	if r != nil {
		r.Seconds = time.Since(start).Seconds()
	}
	return r, err
}

// Interrupt stops the running cell.
func (m *Manager) Interrupt(p *project.Project, lang string) error {
	m.mu.Lock()
	s := m.slots[key(p, lang)]
	m.mu.Unlock()
	if s == nil || s.s == nil {
		return errors.New("that kernel is not running")
	}
	return s.s.Interrupt()
}

// Reset ends a session, forgetting its variables.
func (m *Manager) Reset(p *project.Project, lang string) error {
	m.mu.Lock()
	k := key(p, lang)
	s := m.slots[k]
	delete(m.slots, k)
	m.mu.Unlock()
	if s == nil {
		return nil
	}
	if s.s != nil {
		_ = s.s.Interrupt()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.close()
	return nil
}

// Running lists open sessions of a project.
func (m *Manager) Running(p *project.Project) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, l := range Languages() {
		if _, ok := m.slots[key(p, l.ID())]; ok {
			out = append(out, l.ID())
		}
	}
	return out
}

// Close ends every session.
func (m *Manager) Close() {
	m.mu.Lock()
	slots := m.slots
	m.slots = map[string]*slot{}
	m.mu.Unlock()
	select {
	case <-m.done:
	default:
		close(m.done)
	}
	for _, s := range slots {
		s.close()
	}
}
