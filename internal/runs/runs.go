// Package runs stores run history under <project>/runs/<id>/ and manages
// running jobs (live output, cancel).
//
// The run.json format is a superset of the old prototype's, so runs recorded
// by the Electron build still list, plot and export.
package runs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Signal is one named series. Time is the shared x axis (seconds, or a
// swept parameter for sweep summaries).
type Signal struct {
	Label  string    `json:"label"`
	Unit   string    `json:"unit,omitempty"`
	XLabel string    `json:"xlabel,omitempty"`
	XUnit  string    `json:"xunit,omitempty"`
	Time   []float64 `json:"time"`
	Values []float64 `json:"values"`
}

// Variable is a summary of one name left in a script's namespace.
type Variable struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Summary string    `json:"summary"`
	Shape   string    `json:"shape,omitempty"`
	Data    []float64 `json:"data,omitempty"`
}

// Run is the on-disk record (runs/<id>/run.json).
type Run struct {
	Format     string         `json:"format,omitempty"`
	OK         bool           `json:"ok"`
	ID         string         `json:"run_id"`
	Tool       string         `json:"tool_id"`
	Title      string         `json:"title"`
	Source     string         `json:"source,omitempty"`
	Status     string         `json:"status,omitempty"` // running, done, failed, cancelled
	Error      string         `json:"error,omitempty"`
	Started    string         `json:"started,omitempty"`
	Finished   string         `json:"finished,omitempty"`
	DurationMS int64          `json:"duration_ms,omitempty"`
	Group      string         `json:"group,omitempty"`
	Sweep      *SweepPoint    `json:"sweep,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	Signals    []Signal       `json:"signals"`
	Variables  []Variable     `json:"variables,omitempty"`
	Legacy     bool           `json:"legacy,omitempty"`
}

// SweepPoint records which swept value produced a run.
type SweepPoint struct {
	Param string  `json:"param"`
	Value float64 `json:"value"`
	Index int     `json:"index"`
	Count int     `json:"count"`
}

// Summary is what the run history list needs.
type Summary struct {
	ID         string      `json:"run_id"`
	Tool       string      `json:"tool_id"`
	Title      string      `json:"title"`
	Source     string      `json:"source,omitempty"`
	Status     string      `json:"status"`
	Error      string      `json:"error,omitempty"`
	Started    string      `json:"started,omitempty"`
	DurationMS int64       `json:"duration_ms,omitempty"`
	Group      string      `json:"group,omitempty"`
	Sweep      *SweepPoint `json:"sweep,omitempty"`
	Signals    []string    `json:"signals"`
	Legacy     bool        `json:"legacy,omitempty"`
}

// NewID makes a sortable run id.
func NewID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().UTC().Format("20060102-150405.000") + "-" + hex.EncodeToString(b)
}

func cleanID(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") || strings.HasPrefix(id, ".") {
		return "", errors.New("invalid run id")
	}
	return id, nil
}

// Store reads and writes run records for one project root.
type Store struct{ Root string }

func (s Store) dir(id string) (string, error) {
	id, err := cleanID(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.Root, "runs", id), nil
}

// Save writes run.json atomically.
func (s Store) Save(r *Run) error {
	d, err := s.dir(r.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	r.Format = "crimson-run/2"
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(d, ".run.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(d, "run.json"))
}

// Load reads one run, filling defaults for prototype-era records.
func (s Store) Load(id string) (*Run, error) {
	d, err := s.dir(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(d, "run.json"))
	if err != nil {
		return nil, err
	}
	var r Run
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("run %s: %w", id, err)
	}
	r.ID = id
	if r.Format == "" {
		r.Legacy = true
		if r.Status == "" {
			if r.OK {
				r.Status = "done"
			} else {
				r.Status = "failed"
			}
		}
		if r.Started == "" {
			if st, err := os.Stat(filepath.Join(d, "run.json")); err == nil {
				r.Started = st.ModTime().UTC().Format(time.RFC3339)
			}
		}
	}
	if r.Title == "" {
		r.Title = r.Tool
	}
	return &r, nil
}

// LogPath is where a run's console output is written.
func (s Store) LogPath(id string) (string, error) {
	d, err := s.dir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "output.log"), nil
}

// List returns run summaries, newest first.
func (s Store) List() ([]Summary, error) {
	items, err := os.ReadDir(filepath.Join(s.Root, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return []Summary{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Summary{}
	for _, it := range items {
		if !it.IsDir() || strings.HasPrefix(it.Name(), ".") {
			continue
		}
		r, err := s.Load(it.Name())
		if err != nil {
			continue
		}
		sum := Summary{ID: r.ID, Tool: r.Tool, Title: r.Title, Source: r.Source, Status: r.Status, Error: r.Error,
			Started: r.Started, DurationMS: r.DurationMS, Group: r.Group, Sweep: r.Sweep, Legacy: r.Legacy, Signals: []string{}}
		for _, sg := range r.Signals {
			sum.Signals = append(sum.Signals, sg.Label)
		}
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Started != out[j].Started {
			return out[i].Started > out[j].Started
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Delete removes a run folder.
func (s Store) Delete(id string) error {
	d, err := s.dir(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(d, "run.json")); err != nil {
		return errors.New("no such run")
	}
	return os.RemoveAll(d)
}

// Job is a run in progress. It owns a cancel func and a log buffer.
type Job struct {
	ID     string
	Cancel context.CancelFunc
	mu     sync.Mutex
	log    strings.Builder
	status string
	runIDs []string
	done   chan struct{}
}

// Write appends console output (io.Writer).
func (j *Job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.log.Len() < 8<<20 {
		j.log.Write(p)
	}
	return len(p), nil
}

// Logf appends a formatted line.
func (j *Job) Logf(format string, a ...any) { fmt.Fprintf(j, format+"\n", a...) }

// AddRun records a run id produced by this job (sweeps make several).
func (j *Job) AddRun(id string) {
	j.mu.Lock()
	j.runIDs = append(j.runIDs, id)
	j.mu.Unlock()
}

// Snapshot returns status, output from offset, and produced run ids.
func (j *Job) Snapshot(offset int) (string, string, int, []string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.log.String()
	if offset < 0 || offset > len(s) {
		offset = 0
	}
	ids := append([]string(nil), j.runIDs...)
	return j.status, s[offset:], len(s), ids
}

func (j *Job) setStatus(s string) {
	j.mu.Lock()
	j.status = s
	j.mu.Unlock()
}

// Manager tracks live jobs.
type Manager struct {
	mu   sync.Mutex
	jobs map[string]*Job
}

func NewManager() *Manager { return &Manager{jobs: map[string]*Job{}} }

// Start launches fn in the background. fn returns the final status.
func (m *Manager) Start(fn func(ctx context.Context, j *Job) string) *Job {
	ctx, cancel := context.WithCancel(context.Background())
	j := &Job{ID: NewID(), Cancel: cancel, status: "running", done: make(chan struct{})}
	m.mu.Lock()
	m.jobs[j.ID] = j
	m.mu.Unlock()
	go func() {
		defer cancel()
		defer close(j.done)
		status := func() (s string) {
			defer func() {
				if r := recover(); r != nil {
					j.Logf("internal error: %v", r)
					s = "failed"
				}
			}()
			return fn(ctx, j)
		}()
		j.setStatus(status)
		// Keep finished jobs around briefly so the UI can read the tail.
		time.AfterFunc(10*time.Minute, func() {
			m.mu.Lock()
			delete(m.jobs, j.ID)
			m.mu.Unlock()
		})
	}()
	return j
}

// Get returns a job by id.
func (m *Manager) Get(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

// Running reports whether any job is still running.
func (m *Manager) Running() []*Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Job
	for _, j := range m.jobs {
		if st, _, _, _ := j.Snapshot(0); st == "running" {
			out = append(out, j)
		}
	}
	return out
}

// Wait blocks until the job finishes (tests and shutdown).
func (j *Job) Wait() { <-j.done }
