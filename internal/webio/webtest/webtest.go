// Package webtest runs the real server with interactive mounts, for tests.
package webtest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/server"
	"github.com/apv022/crimson/internal/workspace"
)

// Server is a running Crimson server with one project called "P".
type Server struct {
	T       *testing.T
	URL     string
	Core    *actions.Core
	Project *project.Project
	Owner   string
	Agent   string
}

// Start serves the mount that make returns.
func Start(t *testing.T, name string, mk func(*actions.Core) http.Handler) *Server {
	t.Helper()
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	core := actions.New(w, "test")
	t.Cleanup(func() { core.Close(context.Background()) })
	if _, err := project.Create(filepath.Join(dir, "p"), "P", ""); err != nil {
		t.Fatal(err)
	}
	p, err := core.OpenProject(filepath.Join(dir, "p"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := server.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	agent, err := w.NewToken("helper")
	if err != nil {
		t.Fatal(err)
	}
	h := mk(core)
	ts := httptest.NewUnstartedServer(nil)
	auth := server.NewLocal(owner, server.Hosts(ts.Listener.Addr(), nil), w.AgentFor)
	ts.Config.Handler = server.New(server.Options{Core: core, Auth: auth, Mounts: []server.Mount{{Name: name, Handler: h}},
		Web: fstest.MapFS{"index.html": {Data: []byte("x")}}})
	ts.Start()
	t.Cleanup(func() {
		if c, ok := h.(interface{ Close() }); ok {
			c.Close()
		}
		ts.CloseClientConnections()
		ts.Close()
	})
	return &Server{T: t, URL: ts.URL + "/api/v1/" + name, Core: core, Project: p, Owner: owner, Agent: agent}
}

// Write creates a project file.
func (s *Server) Write(rel, text string) {
	s.T.Helper()
	if err := s.Project.WriteBytes(rel, []byte(text)); err != nil {
		s.T.Fatal(err)
	}
}

// Read returns a project file's text, or "".
func (s *Server) Read(rel string) string {
	b, _ := os.ReadFile(filepath.Join(s.Project.Root, filepath.FromSlash(rel)))
	return string(b)
}

// As posts body as the holder of token and returns status and answer.
func (s *Server) As(token, path string, body any) (int, map[string]any) {
	s.T.Helper()
	b, ok := body.([]byte)
	if !ok {
		var err error
		if b, err = json.Marshal(body); err != nil {
			s.T.Fatal(err)
		}
	}
	r, err := http.NewRequest("POST", s.URL+path, bytes.NewReader(b))
	if err != nil {
		s.T.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		s.T.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

// Post is As the owner, expecting success.
func (s *Server) Post(path string, body any) map[string]any {
	s.T.Helper()
	code, out := s.As(s.Owner, path, body)
	if code != 200 {
		s.T.Fatalf("%s: %d %v", path, code, out)
	}
	return out
}

// Event is one server-sent event.
type Event struct{ ID, Name, Data string }

// Stream follows an event stream until stop is called.
func (s *Server) Stream(path, last string) (events <-chan Event, stop func()) {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	r, err := http.NewRequestWithContext(ctx, "GET", s.URL+path, nil)
	if err != nil {
		s.T.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+s.Owner)
	if last != "" {
		r.Header.Set("Last-Event-ID", last)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		s.T.Fatal(err)
	}
	if res.StatusCode != 200 {
		s.T.Fatalf("stream: %d", res.StatusCode)
	}
	out := make(chan Event, 1024)
	go func() {
		defer close(out)
		defer res.Body.Close()
		rd := bufio.NewReader(res.Body)
		var e Event
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			switch {
			case line == "" && e.Name != "":
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
				e = Event{}
			case strings.HasPrefix(line, "id: "):
				e.ID = line[4:]
			case strings.HasPrefix(line, "event: "):
				e.Name = line[7:]
			case strings.HasPrefix(line, "data: "):
				e.Data = line[6:]
			}
		}
	}()
	s.T.Cleanup(cancel)
	return out, cancel
}
