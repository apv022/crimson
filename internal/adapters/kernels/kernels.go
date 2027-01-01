// Package kernels provides the persistent Python, Octave and Julia sessions.
//
// Each interpreter runs in the sandbox with a private scratch folder as its
// working folder, the project writable and no network. Crimson writes a cell to
// the scratch folder, sends its number to the interpreter, reads whatever it
// prints up to a marker, and then picks up a JSON reply with the error,
// variables and figures.
package kernels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/adapters/langkit"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/kernel"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

const (
	marker     = "\x1ecrimson-done "
	maxOutput  = 1 << 20
	sessionMax = 7 * 24 * time.Hour
	// After an interrupt: a second one, then the end of the session.
	interruptAgain = 4 * time.Second
	interruptKill  = 10 * time.Second
)

type language struct {
	id, title, ext string
	find           func(*tools.Registry) (*tools.Tool, error)
	args           func(helpers string, s kernel.Start) []string
	// request is what Crimson writes to run a cell.
	request func(scratch string, cell int) string
	// repl languages read requests on stdin; the others on descriptor 3 so
	// that user code cannot swallow them.
	repl bool
}

func init() {
	number := func(_ string, cell int) string { return strconv.Itoa(cell) + "\n" }
	kernel.Register(&language{id: "python", title: "Python", ext: ".py", find: python, request: number,
		args: func(helpers string, s kernel.Start) []string {
			return []string{"-E", "-s", filepath.Join(helpers, "crimson_kernel.py"), s.Project, s.Scratch}
		}})
	kernel.Register(&language{id: "octave", title: "Octave", ext: ".m", repl: true,
		find: func(r *tools.Registry) (*tools.Tool, error) { return r.Find("octave") },
		args: func(string, kernel.Start) []string { return langkit.OctaveArgs() },
		request: func(scratch string, cell int) string {
			// Two statements: an interrupt ends the first, the second still answers.
			return fmt.Sprintf("crimson_cell (%[1]s, %[2]d);\ncrimson_done (%[1]s, %[2]d);\n", quote(scratch), cell)
		}})
	kernel.Register(&language{id: "julia", title: "Julia", ext: ".jl", request: number,
		find: func(r *tools.Registry) (*tools.Tool, error) { return r.Find("julia") },
		args: func(helpers string, s kernel.Start) []string {
			return langkit.JuliaArgs(filepath.Join(helpers, "crimson.jl"), "kernel", s.Project, s.Scratch)
		}})
}

func python(r *tools.Registry) (*tools.Tool, error) {
	for _, mods := range [][]string{{"numpy", "scipy", "matplotlib"}, {"numpy", "scipy"}, {"numpy"}} {
		if t, err := r.Python(mods...); err == nil {
			return t, nil
		}
	}
	return r.Python()
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func (l *language) ID() string    { return l.id }
func (l *language) Title() string { return l.title }

// Available implements kernel.Language.
func (l *language) Available(r *tools.Registry) error {
	_, err := l.find(r)
	return err
}

// Start implements kernel.Language.
func (l *language) Start(ctx context.Context, s kernel.Start) (kernel.Session, error) {
	t, err := l.find(s.Tools)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(s.Project+s.Scratch, "\n\r") {
		return nil, errors.New("the project's folder name has a line break, which kernels do not support")
	}
	helpers, err := langkit.Extract(l.id, s.Scratch)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(s.Scratch, "cells"), 0o700); err != nil {
		return nil, err
	}
	in, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	// The shell joins stderr to stdout, which keeps the order of what is
	// printed, and moves the request pipe out of the way of user code.
	setup := `exec 3<&0 </dev/null; exec "$@" 2>&1`
	if l.repl {
		setup = `exec "$@" 2>&1`
	}
	se := &session{lang: l, scratch: s.Scratch, in: out}
	// Exec starts output collection per cell, so lines before the first cell
	// (start-up warnings) are dropped.
	p, err := s.Sandbox.Start(ctx, sandbox.Cmd{
		Path: "/bin/sh", Args: append([]string{"-c", setup, "sh", t.Path}, l.args(helpers, s)...),
		Dir: s.Scratch, Stdin: in, Env: t.Env, ReadOnly: append(t.ReadOnly, t.Path), Writable: []string{s.Project}, Protect: protected(s.Project), PathDirs: []string{filepath.Dir(t.Path)},
	}, sandbox.Limits{Timeout: sessionMax}, func(_, line string) { se.line(line) })
	if err != nil {
		out.Close()
		return nil, err
	}
	se.proc = p
	if l.repl {
		if _, err := fmt.Fprintf(out, "warning ('off', 'Octave:shadowed-function'); addpath (%s); crimson_setup (); cd (%s);\n", quote(helpers), quote(s.Project)); err != nil {
			_ = se.Close()
			return nil, fmt.Errorf("%s did not start: %w", l.title, err)
		}
	}
	return se, nil
}

// protected are the parts of a project that code in a kernel can read but not
// change: what the owner's own Git would act on, and the records of runs.
func protected(root string) []string {
	var out []string
	for _, rel := range []string{".git", "runs"} {
		if p, err := safepath.Resolve(root, rel, false); err == nil {
			out = append(out, p)
		}
	}
	return out
}

type session struct {
	lang    *language
	scratch string
	proc    *sandbox.Process
	in      *os.File
	cell    int // only Exec touches it

	mu       sync.Mutex
	running  chan struct{} // closed when the running cell has answered; nil when idle
	want     string        // the marker line of the running cell
	text     strings.Builder
	dropped  bool
	stopping bool // an interrupt is being escalated
	killed   bool // the interrupt had to end the session
}

func (s *session) line(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		return
	}
	// The marker follows directly on output without a final line break.
	rest, done := strings.CutSuffix(line, s.want)
	if !done {
		rest += "\n"
	}
	if s.text.Len()+len(rest) > maxOutput {
		s.dropped = true
	} else {
		s.text.WriteString(rest)
	}
	if done {
		close(s.running)
		s.running = nil
	}
}

// Exec implements kernel.Session.
func (s *session) Exec(ctx context.Context, code string) (*kernel.Reply, error) {
	s.cell++
	// Earlier cells can have left links here, so nothing follows them.
	base := "cells/" + strconv.Itoa(s.cell)
	if _, err := safepath.CreateIn(s.scratch, base+s.lang.ext, strings.NewReader(code), 0o600); err != nil {
		return nil, fmt.Errorf("the session's own folder was changed; reset it: %w", err)
	}
	defer func() {
		_ = safepath.RemoveIn(s.scratch, base+s.lang.ext)
		_ = safepath.RemoveIn(s.scratch, base+".json")
	}()
	done := make(chan struct{})
	s.mu.Lock()
	s.text.Reset()
	s.dropped, s.want, s.running = false, marker+strconv.Itoa(s.cell), done
	s.mu.Unlock()
	if _, err := s.in.WriteString(s.lang.request(s.scratch, s.cell)); err != nil {
		return s.ended("the " + s.lang.title + " session has ended; run the cell again to start a new one"), nil
	}
	timedOut := ""
	select {
	case <-done:
	case <-s.proc.Done():
		s.mu.Lock()
		killed := s.killed
		s.mu.Unlock()
		if killed {
			return s.ended("interrupted; the cell did not stop by itself, so the session ended and its variables are lost"), nil
		}
		return s.ended("the " + s.lang.title + " session ended while running this cell (exit, crash or out of memory); its variables are lost"), nil
	case <-ctx.Done():
		timedOut = "stopped: the cell ran past its time limit"
		if errors.Is(ctx.Err(), context.Canceled) {
			timedOut = "stopped: the request was cancelled"
		}
		_ = s.Interrupt()
		select {
		case <-done:
		case <-s.proc.Done():
			return s.ended(timedOut + "; the session ended and its variables are lost"), nil
		}
	}
	r := &kernel.Reply{}
	var got struct {
		Error     string            `json:"error"`
		Variables []kernel.Variable `json:"variables"`
		Views     []op.View         `json:"views"`
	}
	reply, err := safepath.ReadIn(s.scratch, base+".json", jsonx.MaxRecord)
	if err == nil {
		err = json.Unmarshal(reply, &got)
	}
	if err != nil {
		r.Error = "the reply could not be read: " + err.Error()
	} else {
		r.Error, r.Variables, r.Views = got.Error, got.Variables, s.images(got.Views)
	}
	if timedOut != "" {
		r.Error = timedOut
	}
	r.Stdout = s.output()
	return r, nil
}

// images inlines figures that a session left in its scratch folder, because
// a cell has no run folder to keep files in.
func (s *session) images(views []op.View) []op.View {
	const limit = 4 << 20
	out := views[:0]
	for _, v := range views {
		if v.Type == op.ViewImage && !strings.HasPrefix(v.File, "data:") {
			uri, err := dataURI(s.scratch, v.File, limit)
			if err != nil {
				v = op.View{Type: op.ViewText, Title: v.Title, Text: "The figure could not be shown: " + err.Error()}
			} else {
				v.File = uri
			}
		}
		out = append(out, v)
	}
	return out
}

func (s *session) ended(why string) *kernel.Reply {
	s.mu.Lock()
	s.running = nil
	s.mu.Unlock()
	return &kernel.Reply{Stdout: s.output(), Error: why}
}

func (s *session) output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	text := s.text.String()
	if s.dropped {
		text += "\n[output beyond 1 MB was dropped]\n"
	}
	return strings.ToValidUTF8(text, "?")
}

// Interrupt implements kernel.Session. A cell that ignores it loses the
// session after a while.
func (s *session) Interrupt() error {
	s.mu.Lock()
	running := s.running
	if running == nil || s.stopping {
		s.mu.Unlock()
		return nil
	}
	s.stopping = true
	s.mu.Unlock()
	err := s.proc.Interrupt()
	go func() {
		defer func() {
			s.mu.Lock()
			s.stopping = false
			s.mu.Unlock()
		}()
		start := time.Now()
		for {
			select {
			case <-running:
				return
			case <-s.proc.Done():
				return
			case <-time.After(interruptAgain):
			}
			if time.Since(start) >= interruptKill {
				s.mu.Lock()
				s.killed = true
				s.mu.Unlock()
				s.proc.Kill()
				return
			}
			_ = s.proc.Interrupt()
		}
	}()
	return err
}

// Close implements kernel.Session.
func (s *session) Close() error {
	_ = s.in.Close()
	select {
	case <-s.proc.Done():
		return nil
	case <-time.After(200 * time.Millisecond):
	}
	s.proc.Kill()
	select {
	case <-s.proc.Done():
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("the interpreter did not stop")
	}
}

// Alive implements kernel.Session.
func (s *session) Alive() bool {
	select {
	case <-s.proc.Done():
		return false
	default:
		return true
	}
}
