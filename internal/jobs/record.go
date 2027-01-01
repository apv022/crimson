// Package jobs runs operations as persistent jobs: queued, run in a fresh
// working folder with copies of their inputs, streamed, cancellable, and
// recorded with enough provenance to reproduce them.
//
// A run lives in <project>/runs/<id>/:
//
//	run.json    what ran, with which inputs and solvers, and how it ended
//	output.log  everything the solvers printed
//	views/      plots, tables, meshes and fields, one file each
//	work/       the working folder: input copies and solver output
package jobs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/checks"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
)

// Format of run records.
const Format = "crimson-run/3"

// Statuses.
const (
	Queued      = "queued"
	Running     = "running"
	Paused      = "paused"
	Succeeded   = "succeeded"
	Failed      = "failed"
	Cancelled   = "cancelled"
	Interrupted = "interrupted"
	TimedOut    = "timeout"
)

// Terminal reports whether a status is final.
func Terminal(status string) bool {
	switch status {
	case Queued, Running, Paused:
		return false
	}
	return true
}

// Actor is who asked for something.
type Actor struct {
	Kind string `json:"kind"` // person, agent, app, system
	ID   string `json:"id,omitempty"`
	Via  string `json:"via,omitempty"` // ui, cli, sol, mcp
}

// String renders "agent raygent".
func (a Actor) String() string {
	if a.ID == "" {
		return a.Kind
	}
	return a.Kind + " " + a.ID
}

// IsPerson reports whether the actor is the owner acting directly.
func (a Actor) IsPerson() bool { return a.Kind == "person" }

// Input is a snapshotted input file.
type Input struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// Solver is an external program that was used.
type Solver struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path"`
}

// ViewRef points at a stored view.
type ViewRef struct {
	Index int    `json:"index"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// Artifact is a file the run produced.
type Artifact struct {
	Path   string `json:"path"` // relative to the run's work folder
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
	Kind   string `json:"kind"`
}

// RunError explains a failure.
type RunError struct {
	Code    string `json:"code"` // invalid, missing_tool, solver, timeout, cancelled, internal
	Message string `json:"message"`
}

// SweepPoint records which value of a sweep or search produced a child run.
type SweepPoint struct {
	Param string `json:"param"`
	Value any    `json:"value"`
	Index int    `json:"index"`
	Count int    `json:"count,omitempty"`
}

// Owner is the process that was running the job.
type Owner struct {
	PID   int    `json:"pid"`
	Start string `json:"start,omitempty"` // process start time, against PID reuse
}

// Record is run.json.
type Record struct {
	Format    string    `json:"format"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind,omitempty"` // "", sweep, optimize, pipeline
	Operation string    `json:"operation"`
	Study     string    `json:"study,omitempty"`
	Status    string    `json:"status"`
	Actor     Actor     `json:"actor"`
	Created   time.Time `json:"created"`
	Started   time.Time `json:"started,omitzero"`
	Finished  time.Time `json:"finished,omitzero"`

	Params   map[string]any `json:"params,omitempty"`   // as requested
	Resolved map[string]any `json:"resolved,omitempty"` // defaults filled, SI units
	Timeout  float64        `json:"timeoutSeconds,omitempty"`

	Inputs  []Input  `json:"inputs,omitempty"`
	Solvers []Solver `json:"solvers,omitempty"`
	Sandbox string   `json:"sandbox,omitempty"`
	Usage   op.Usage `json:"usage,omitzero"`
	Build   string   `json:"crimson,omitempty"` // Crimson version

	Progress float64 `json:"progress,omitempty"`
	Message  string  `json:"message,omitempty"`

	Error       *RunError            `json:"error,omitempty"`
	Metrics     map[string]op.Metric `json:"metrics,omitempty"`
	Views       []ViewRef            `json:"views,omitempty"`
	Warnings    []string             `json:"warnings,omitempty"`
	Assumptions []string             `json:"assumptions,omitempty"`
	Diagnostics []op.Diagnostic      `json:"diagnostics,omitempty"`
	Artifacts   []Artifact           `json:"artifacts,omitempty"`
	Checks      []checks.Outcome     `json:"checks,omitempty"`
	Check       string               `json:"check,omitempty"` // worst check outcome

	Parent   string      `json:"parent,omitempty"`
	Children []string    `json:"children,omitempty"`
	Point    *SweepPoint `json:"point,omitempty"`
	RetryOf  string      `json:"retryOf,omitempty"`
	RerunOf  string      `json:"rerunOf,omitempty"`

	Owner  *Owner `json:"owner,omitempty"`
	Legacy bool   `json:"legacy,omitempty"`
}

// Summary is the run list entry.
type Summary struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Kind      string      `json:"kind,omitempty"`
	Operation string      `json:"operation"`
	Study     string      `json:"study,omitempty"`
	Status    string      `json:"status"`
	Check     string      `json:"check,omitempty"`
	Actor     Actor       `json:"actor"`
	Created   time.Time   `json:"created"`
	Seconds   float64     `json:"seconds,omitempty"`
	Progress  float64     `json:"progress,omitempty"`
	Message   string      `json:"message,omitempty"`
	Error     string      `json:"error,omitempty"`
	Parent    string      `json:"parent,omitempty"`
	Point     *SweepPoint `json:"point,omitempty"`
	Legacy    bool        `json:"legacy,omitempty"`
}

// Summary shortens a record.
func (r *Record) Summary() Summary {
	s := Summary{ID: r.ID, Title: r.Title, Kind: r.Kind, Operation: r.Operation, Study: r.Study, Status: r.Status, Check: r.Check,
		Actor: r.Actor, Created: r.Created, Progress: r.Progress, Message: r.Message, Parent: r.Parent, Point: r.Point, Legacy: r.Legacy}
	if !r.Started.IsZero() {
		end := r.Finished
		if end.IsZero() {
			end = time.Now()
		}
		s.Seconds = end.Sub(r.Started).Seconds()
	}
	if r.Error != nil {
		s.Error = r.Error.Message
	}
	return s
}

// NewID returns a sortable run id.
func NewID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// ValidID rejects anything that is not a plain folder name.
func ValidID(id string) error {
	if id == "" || len(id) > 100 || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") || strings.HasPrefix(id, ".") {
		return fmt.Errorf("invalid run id %q", id)
	}
	return nil
}

// Dir returns the folder of run id, refusing links.
func Dir(p *project.Project, id string) (string, error) {
	if err := ValidID(id); err != nil {
		return "", err
	}
	dir, err := p.Resolve("runs/"+id, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("there is no run %q", id)
	}
	if err != nil {
		return "", err
	}
	return dir, nil
}

// ReadRecord loads run.json from disk, converting the records written by the
// Electron prototype and by the first Go rewrite. Nothing is written.
func ReadRecord(p *project.Project, id string) (*Record, error) {
	dir, err := Dir(p, id)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "run.json")
	var probe struct {
		Format string `json:"format"`
	}
	if err := jsonx.ReadFile(path, &probe); err != nil {
		return nil, fmt.Errorf("run %s: %w", id, err)
	}
	if probe.Format == Format {
		var r Record
		if err := jsonx.ReadFile(path, &r); err != nil {
			return nil, fmt.Errorf("run %s: %w", id, err)
		}
		r.ID = id
		return &r, nil
	}
	return readLegacy(path, id)
}

// List returns run summaries, newest first. Unreadable runs are listed as
// failed rather than hidden.
func List(p *project.Project, limit int) ([]Summary, error) {
	dir, err := p.Resolve("runs", false)
	if errors.Is(err, fs.ErrNotExist) {
		return []Summary{}, nil
	}
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []Summary{}
	for _, it := range items {
		if !it.IsDir() || strings.HasPrefix(it.Name(), ".") {
			continue
		}
		r, err := ReadRecord(p, it.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			info, _ := it.Info()
			s := Summary{ID: it.Name(), Title: it.Name(), Status: Failed, Error: err.Error()}
			if info != nil {
				s.Created = info.ModTime()
			}
			out = append(out, s)
			continue
		}
		out = append(out, r.Summary())
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
