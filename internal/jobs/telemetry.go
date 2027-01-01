package jobs

// Live telemetry: samples that a running solver script reports are appended to
// the run's telemetry.jsonl and sent to open pages in small batches. The file
// is outside the solver's working folder, so only Crimson writes it.

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/project"
)

const (
	telemetryFile = "telemetry.jsonl"
	maxSamples    = 20000
	maxTelemetry  = 8 << 20
	sampleBatch   = 250 * time.Millisecond
)

type sampler struct {
	path    string
	mu      sync.Mutex
	f       *os.File // opened on the first sample
	n, size int
	pending []json.RawMessage
	first   int // index of pending[0]
	timer   *time.Timer
	emit    func(first int, samples []json.RawMessage)
	closed  bool
}

func newSampler(dir string, emit func(int, []json.RawMessage)) *sampler {
	return &sampler{path: filepath.Join(dir, telemetryFile), emit: emit}
}

// Add records one sample. line is valid JSON.
func (s *sampler) Add(line json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.n >= maxSamples || s.size+len(line) > maxTelemetry {
		return
	}
	if s.f == nil {
		f, err := os.OpenFile(s.path, os.O_CREATE|os.O_EXCL|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		s.f = f
	}
	line = append(json.RawMessage(nil), line...)
	if _, err := s.f.Write(append(line, '\n')); err != nil {
		return
	}
	s.n++
	s.size += len(line) + 1
	if len(s.pending) == 0 {
		s.first = s.n - 1
		s.timer = time.AfterFunc(sampleBatch, s.flush)
	}
	s.pending = append(s.pending, line)
}

func (s *sampler) flush() {
	s.mu.Lock()
	batch, first := s.pending, s.first
	s.pending = nil
	s.mu.Unlock()
	if len(batch) > 0 {
		s.emit(first, batch)
	}
}

// Close sends what is left.
func (s *sampler) Close() {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	s.flush()
	s.mu.Lock()
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
	s.mu.Unlock()
}

// Telemetry returns the samples of a run from index after on, at most limit of
// them, and the index to ask from next.
func Telemetry(p *project.Project, id string, after, limit int) ([]json.RawMessage, int, error) {
	dir, err := Dir(p, id)
	if err != nil {
		return nil, 0, err
	}
	out := []json.RawMessage{}
	st, err := os.Lstat(filepath.Join(dir, telemetryFile))
	if errors.Is(err, fs.ErrNotExist) {
		return out, 0, nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return nil, 0, errors.New("the run's telemetry cannot be read")
	}
	f, err := os.Open(filepath.Join(dir, telemetryFile))
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	after = max(0, after)
	if limit <= 0 || limit > maxSamples {
		limit = maxSamples
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for i := 0; sc.Scan(); i++ {
		if i < after {
			continue
		}
		if len(out) >= limit {
			break
		}
		if b := sc.Bytes(); json.Valid(b) {
			out = append(out, append(json.RawMessage(nil), b...))
		}
	}
	return out, max(after, 0) + len(out), nil
}
