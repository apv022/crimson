package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/apv022/crimson/internal/jsonx"
)

// What agents overwrite or delete is kept here, in Crimson's own folder, where
// code that runs in the project cannot reach it.

// Version is the earlier content of a project file.
type Version struct {
	ID     string    `json:"version"`
	Path   string    `json:"path"`
	Time   time.Time `json:"replaced"`
	By     string    `json:"by"`     // who replaced it
	Action string    `json:"action"` // write_file, delete_file ...
	Size   int64     `json:"size"`
	SHA256 string    `json:"sha256"`
	// Agent marks content that an agent had written itself. It is the first to
	// go when there is too much.
	Agent bool `json:"byAgent,omitempty"`
}

type history struct {
	Versions []Version `json:"versions"` // oldest first
	// Written is the hash of what an agent last wrote to a path.
	Written map[string]string `json:"written,omitempty"`
}

// Limits of what is kept for one project.
const (
	MaxVersionBytes = 32 << 20
	maxHistoryBytes = 256 << 20
	maxWritten      = 10000
)

var maxVersions = 2000

var projectID = regexp.MustCompile(`^p[0-9a-f]{12}$`)

func (w *Workspace) historyDir(project string) (string, error) {
	if !projectID.MatchString(project) {
		return "", fmt.Errorf("bad project id %q", project)
	}
	return filepath.Join(w.Dir, "history", project), nil
}

func readHistory(dir string) (*history, error) {
	h := &history{}
	err := jsonx.ReadFile(filepath.Join(dir, "index.json"), h)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return h, err
}

// changeHistory edits a project's history under a lock shared with other
// Crimson processes, and drops what is over the limits.
func (w *Workspace) changeHistory(project string, fn func(dir string, h *history) error) error {
	dir, err := w.historyDir(project)
	if err != nil {
		return err
	}
	defer w.lock("history")()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	h, err := readHistory(dir)
	if err != nil {
		return err
	}
	if err := fn(dir, h); err != nil {
		return err
	}
	total := int64(0)
	for _, v := range h.Versions {
		total += v.Size
	}
	var gone []string
	for len(h.Versions) > maxVersions || total > maxHistoryBytes {
		// An agent that writes in a loop pushes out its own versions, not the
		// owner's.
		i := max(0, slices.IndexFunc(h.Versions, func(v Version) bool { return v.Agent }))
		total -= h.Versions[i].Size
		gone = append(gone, h.Versions[i].SHA256)
		h.Versions = slices.Delete(h.Versions, i, i+1)
	}
	if len(h.Written) > maxWritten {
		h.Written = nil
	}
	if err := jsonx.WriteFile(filepath.Join(dir, "index.json"), h, 0o600); err != nil {
		return err
	}
	for _, sum := range gone {
		if !slices.ContainsFunc(h.Versions, func(v Version) bool { return v.SHA256 == sum }) {
			_ = os.Remove(filepath.Join(dir, sum))
		}
	}
	return nil
}

// KeepVersion saves the content of a file that an agent is about to replace or
// delete. v holds the path, who does it and how.
func (w *Workspace) KeepVersion(project string, v Version, data []byte) error {
	id := make([]byte, 6)
	_, _ = rand.Read(id)
	v.ID, v.Time, v.Size, v.SHA256 = "v-"+hex.EncodeToString(id), time.Now().UTC(), int64(len(data)), hash(string(data))
	return w.changeHistory(project, func(dir string, h *history) error {
		v.Agent = h.Written[v.Path] == v.SHA256
		file := filepath.Join(dir, v.SHA256)
		if _, err := os.Stat(file); err != nil {
			if err := jsonx.WriteBytes(file, data, 0o600); err != nil {
				return err
			}
		}
		h.Versions = append(h.Versions, v)
		return nil
	})
}

// AgentWrote remembers what an agent wrote to a path, "" when it deleted it.
func (w *Workspace) AgentWrote(project, path, sha256 string) error {
	return w.changeHistory(project, func(_ string, h *history) error {
		if h.Written == nil {
			h.Written = map[string]string{}
		}
		if h.Written[path] = sha256; sha256 == "" {
			delete(h.Written, path)
		}
		return nil
	})
}

// WrittenByAgents tells for each path the hash of what an agent last wrote there.
func (w *Workspace) WrittenByAgents(project string) map[string]string {
	dir, err := w.historyDir(project)
	if err != nil {
		return nil
	}
	h, _ := readHistory(dir)
	if h == nil {
		return nil
	}
	return h.Written
}

// Versions lists what is kept of a project, newest first, of one file or all.
func (w *Workspace) Versions(project, path string) ([]Version, error) {
	dir, err := w.historyDir(project)
	if err != nil {
		return nil, err
	}
	h, err := readHistory(dir)
	if err != nil {
		return nil, err
	}
	out := []Version{}
	for _, v := range slices.Backward(h.Versions) {
		if path == "" || v.Path == path {
			out = append(out, v)
		}
	}
	return out, nil
}

// VersionContent reads one version.
func (w *Workspace) VersionContent(project, id string) (Version, []byte, error) {
	list, err := w.Versions(project, "")
	if err != nil {
		return Version{}, nil, err
	}
	i := slices.IndexFunc(list, func(v Version) bool { return v.ID == id })
	if i < 0 {
		return Version{}, nil, fmt.Errorf("there is no version %q; file_history lists them", id)
	}
	dir, _ := w.historyDir(project)
	b, err := os.ReadFile(filepath.Join(dir, list[i].SHA256))
	if err == nil && hash(string(b)) != list[i].SHA256 {
		err = errors.New("the saved copy is damaged")
	}
	return list[i], b, err
}
