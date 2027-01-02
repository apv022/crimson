// Package workspace is Crimson's per-user state: which project folders it may
// open, agent tokens, pending approvals, settings and the activity log. It
// lives outside every project, so an imported project cannot grant itself
// trust.
package workspace

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/project"

	"github.com/apv022/crimson/internal/proc"
)

// Entry is a registered project folder.
type Entry struct {
	ID    string    `json:"id"`
	Path  string    `json:"path"`
	Name  string    `json:"name"`
	Added time.Time `json:"added"`
	// AgentCode lets agents run code in this project without asking first.
	AgentCode bool `json:"agentCode,omitempty"`
}

// Settings are the owner's preferences.
type Settings struct {
	Sandbox     string `json:"sandbox,omitempty"` // auto, required, off
	Concurrency int    `json:"concurrency,omitempty"`
	// RemoteTerminal lets paired or remote browsers open a shell.
	RemoteTerminal bool `json:"remoteTerminal,omitempty"`
}

type token struct {
	Agent   string    `json:"agent"`
	Hash    string    `json:"hash"`
	Created time.Time `json:"created"`
	// Set on a token that lasts as long as one bridge process.
	PID   int    `json:"pid,omitempty"`
	Start string `json:"start,omitempty"`
}

type state struct {
	Projects []Entry  `json:"projects"`
	Tokens   []token  `json:"tokens,omitempty"`
	Agents   []Agent  `json:"agents,omitempty"`
	Settings Settings `json:"settings"`
}

// Workspace is safe for concurrent use.
type Workspace struct {
	Dir string
	// Roots limits which folders may be registered; empty means any folder
	// the owner names.
	Roots []string
	// ProjectHome is where new projects go by default.
	ProjectHome string

	mu    sync.Mutex
	state state
	mtime time.Time
	seen  map[string]time.Time // agents, when last saved

	amu       sync.Mutex
	approvals []*Approval
}

// DefaultDir is $XDG_STATE_HOME/crimson.
func DefaultDir() (string, error) {
	if v := os.Getenv("CRIMSON_HOME"); v != "" {
		return v, nil
	}
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		return filepath.Join(v, "crimson"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "crimson"), nil
}

// Open loads (or starts) the workspace in dir.
func Open(dir string) (*Workspace, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	w := &Workspace{Dir: dir}
	home, _ := os.UserHomeDir()
	w.ProjectHome = filepath.Join(home, "Crimson")
	if err := w.load(); err != nil {
		return nil, err
	}
	w.amu.Lock()
	err := w.loadApprovals()
	w.amu.Unlock()
	if err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Workspace) file() string { return filepath.Join(w.Dir, "workspace.json") }

// lock takes a lock shared with other Crimson processes using this folder.
func (w *Workspace) lock(name string) (unlock func()) {
	f, err := os.OpenFile(filepath.Join(w.Dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return func() {}
	}
	return func() { f.Close() } // closing releases the lock
}

// change applies fn to the current state on disk and saves it. The caller
// holds w.mu.
func (w *Workspace) change(fn func() error) error {
	defer w.lock("workspace")()
	w.mtime = time.Time{}
	if err := w.load(); err != nil {
		return err
	}
	if err := fn(); err != nil {
		if errors.Is(err, errUnchanged) {
			return nil
		}
		return err
	}
	return w.save()
}

var errUnchanged = errors.New("unchanged")

// load re-reads the state if another process changed it.
func (w *Workspace) load() error {
	st, err := os.Stat(w.file())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.ModTime().Equal(w.mtime) {
		return nil
	}
	var s state
	if err := jsonx.ReadFile(w.file(), &s); err != nil {
		return fmt.Errorf("workspace: %w", err)
	}
	w.state, w.mtime = s, st.ModTime()
	return nil
}

func (w *Workspace) save() error {
	if err := jsonx.WriteFile(w.file(), w.state, 0o600); err != nil {
		return err
	}
	if st, err := os.Stat(w.file()); err == nil {
		w.mtime = st.ModTime()
	}
	return nil
}

// Settings returns the current settings.
func (w *Workspace) Settings() Settings {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.load()
	return w.state.Settings
}

// SetSettings replaces the settings.
func (w *Workspace) SetSettings(s Settings) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.change(func() error { w.state.Settings = s; return nil })
}

// Projects lists registered projects whose folders still exist.
func (w *Workspace) Projects() []Entry {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.load()
	var out []Entry
	for _, e := range w.state.Projects {
		if st, err := os.Stat(e.Path); err == nil && st.IsDir() && w.allowed(e.Path) {
			out = append(out, e)
		}
	}
	return out
}

func (w *Workspace) allowed(path string) bool {
	if len(w.Roots) == 0 {
		return true
	}
	for _, root := range w.Roots {
		r, err := project.Canonical(root)
		if err != nil {
			continue
		}
		if path == r || strings.HasPrefix(path, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// Register opens dir as a project and remembers it.
func (w *Workspace) Register(dir string) (*project.Project, error) {
	p, err := project.Open(dir)
	if err != nil {
		return nil, err
	}
	if w.HoldsState(p.Root) {
		return nil, fmt.Errorf("%s holds Crimson's own state, with the keys that say who is the owner; agents could read it in a project. Open a folder inside it instead", p.Root)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.allowed(p.Root) {
		return nil, fmt.Errorf("%s is outside the folders Crimson may open here (%s)", p.Root, strings.Join(w.Roots, ", "))
	}
	return p, w.change(func() error {
		i := slices.IndexFunc(w.state.Projects, func(e Entry) bool { return e.ID == p.ID })
		switch {
		case i < 0:
			w.state.Projects = append(w.state.Projects, Entry{ID: p.ID, Path: p.Root, Name: p.Name, Added: time.Now().UTC()})
		case w.state.Projects[i].Name != p.Name:
			w.state.Projects[i].Name = p.Name
		default:
			return errUnchanged
		}
		return nil
	})
}

// HoldsState reports whether a folder contains Crimson's state or is in it.
func (w *Workspace) HoldsState(root string) bool {
	state, err := project.Canonical(w.Dir)
	if err != nil {
		return false
	}
	in := func(a, b string) bool {
		rel, err := filepath.Rel(b, a)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return in(state, root) || in(root, state)
}

// Forget removes a project from the list; its files stay. Agents lose what
// they were given in it, should another project take its place.
func (w *Workspace) Forget(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.change(func() error {
		n := len(w.state.Projects)
		w.state.Projects = slices.DeleteFunc(w.state.Projects, func(e Entry) bool { return e.ID == id })
		if len(w.state.Projects) == n {
			return fmt.Errorf("no project %q", id)
		}
		for i := range w.state.Agents {
			a := &w.state.Agents[i]
			a.Projects = slices.DeleteFunc(slices.Clone(a.Projects), func(p string) bool { return p == id })
			if a.Level == LevelCode && len(a.Projects) == 0 {
				a.Level = LevelRun
			}
		}
		return nil
	})
}

// Project opens a registered project by id, name or path.
func (w *Workspace) Project(ref string) (*project.Project, *Entry, error) {
	return w.ProjectAmong(ref, nil)
}

// ProjectAmong is Project among those that may says yes to. The others do not
// exist for the caller, not even in an error message.
func (w *Workspace) ProjectAmong(ref string, may func(Entry) bool) (*project.Project, *Entry, error) {
	if ref == "" {
		return nil, nil, errors.New("name a project")
	}
	entries := w.Projects()
	if may != nil {
		entries = slices.DeleteFunc(entries, func(e Entry) bool { return !may(e) })
	}
	var found []Entry
	for _, e := range entries {
		if e.ID == ref || e.Path == ref {
			found = []Entry{e}
			break
		}
		if strings.EqualFold(e.Name, ref) || filepath.Base(e.Path) == ref {
			found = append(found, e)
		}
	}
	if len(found) == 0 {
		return nil, nil, fmt.Errorf("no project %q; see the projects action", ref)
	}
	if len(found) > 1 {
		return nil, nil, fmt.Errorf("several projects are called %q; use the id", ref)
	}
	p, err := project.Open(found[0].Path)
	if err != nil {
		return nil, nil, err
	}
	// A project inside another one can be swapped for a link by code that may
	// write there. What was opened is one folder, not wherever its name leads.
	if p.ID != found[0].ID {
		return nil, nil, fmt.Errorf("the folder of project %q now leads to %s; open that folder if you mean it", found[0].Name, p.Root)
	}
	return p, &found[0], nil
}

// SetAgentCode records whether agents may run code in a project unasked.
func (w *Workspace) SetAgentCode(id string, on bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.change(func() error {
		i := slices.IndexFunc(w.state.Projects, func(e Entry) bool { return e.ID == id })
		if i < 0 {
			return fmt.Errorf("no project %q", id)
		}
		w.state.Projects[i].AgentCode = on
		return nil
	})
}

var agentName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// NewToken creates a secret for an agent and replaces the one it had; only
// its hash is kept.
func (w *Workspace) NewToken(agent string) (string, error) {
	return w.newToken(agent, 0)
}

// SessionToken creates a secret that lasts as long as this process, beside any
// other the agent holds, so several MCP clients can be connected at once.
func (w *Workspace) SessionToken(agent string) (secret string, forget func(), err error) {
	secret, err = w.newToken(agent, os.Getpid())
	return secret, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		h := hash(secret)
		_ = w.change(func() error {
			w.state.Tokens = slices.DeleteFunc(w.state.Tokens, func(t token) bool { return t.Hash == h })
			return nil
		})
	}, err
}

// CheckAgentName refuses names that a token cannot have.
func CheckAgentName(agent string) error {
	if !agentName.MatchString(agent) {
		return errors.New("agent names are lower-case letters, digits, - and _, at most 32")
	}
	return nil
}

func (w *Workspace) newToken(agent string, pid int) (string, error) {
	if err := CheckAgentName(agent); err != nil {
		return "", err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	secret := "crm_" + base64.RawURLEncoding.EncodeToString(b)
	w.mu.Lock()
	defer w.mu.Unlock()
	return secret, w.change(func() error {
		w.state.Tokens = slices.DeleteFunc(w.state.Tokens, func(t token) bool {
			if t.PID != 0 && !proc.Alive(t.PID, t.Start) {
				return true // its bridge has ended
			}
			return pid == 0 && t.Agent == agent
		})
		t := token{Agent: agent, Hash: hash(secret), Created: time.Now().UTC()}
		if pid != 0 {
			t.PID, t.Start = pid, proc.Start(pid)
		}
		w.state.Tokens = append(w.state.Tokens, t)
		return nil
	})
}

// RevokeToken removes an agent's token.
func (w *Workspace) RevokeToken(agent string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.change(func() error {
		n := len(w.state.Tokens)
		w.state.Tokens = slices.DeleteFunc(w.state.Tokens, func(t token) bool { return t.Agent == agent })
		if n == len(w.state.Tokens) {
			return fmt.Errorf("no token for %q", agent)
		}
		return nil
	})
}

// AgentFor returns the agent a token belongs to.
func (w *Workspace) AgentFor(secret string) (string, bool) {
	if !strings.HasPrefix(secret, "crm_") {
		return "", false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.load()
	h := hash(secret)
	for _, t := range w.state.Tokens {
		if t.Hash == h {
			return t.Agent, true
		}
	}
	return "", false
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Activity is one thing someone did.
type Activity struct {
	Time    time.Time `json:"time"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Project string    `json:"project,omitempty"`
	Run     string    `json:"run,omitempty"`
	Summary string    `json:"summary,omitempty"`
	Error   string    `json:"error,omitempty"`
}

const maxActivityBytes = 2 << 20

// Record appends to the activity log.
func (w *Workspace) Record(a Activity) {
	if a.Time.IsZero() {
		a.Time = time.Now().UTC()
	}
	if len(a.Summary) > 300 {
		a.Summary = a.Summary[:300] + "…"
	}
	if len(a.Error) > 300 {
		a.Error = a.Error[:300] + "…"
	}
	b, err := json.Marshal(a)
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	path := filepath.Join(w.Dir, "activity.jsonl")
	if st, err := os.Stat(path); err == nil && st.Size() > maxActivityBytes {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// Recent returns up to n latest activities, newest first.
func (w *Workspace) Recent(n int) []Activity {
	w.mu.Lock()
	defer w.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(w.Dir, "activity.jsonl"))
	if err != nil {
		return []Activity{}
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	out := []Activity{}
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		var a Activity
		if json.Unmarshal([]byte(lines[i]), &a) == nil {
			out = append(out, a)
		}
	}
	return out
}
