// Package packs installs Crimson's solver packs: one file per pack, built from
// pinned upstream packages by packaging/packs.py, unpacked into the user's own
// data folder. Nothing here uses the network, and only the packs that this
// Crimson was built with are accepted, because a pack is a set of programs.
package packs

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/apv022/crimson/internal/jsonx"
)

const format = "crimson-pack/1"

//go:embed known.json
var knownJSON []byte

// Known is a pack that this Crimson was built with. ID is the SHA-256 of the
// pack's manifest, which in turn holds the hash of every file.
type Known struct {
	Name       string   `json:"-"`
	File       string   `json:"file"`
	ID         string   `json:"id"`
	Version    string   `json:"version"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Requires   []string `json:"requires"`
	Tools      []string `json:"tools"`
	Packed     int64    `json:"packed"`
	Unpacked   int64    `json:"unpacked"`
	Files      int      `json:"files"`
	Components int      `json:"components"`
}

func (k Known) folder() string { return k.Name + "-" + k.Version + "-" + k.ID[:8] }

// Component is one upstream package inside a pack.
type Component struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	License  string `json:"license"`
	Home     string `json:"home,omitempty"`
	Download string `json:"download"`
	SHA256   string `json:"sha256"`
	Recipe   string `json:"recipe,omitempty"`
	Source   []struct {
		URL    string `json:"url"`
		SHA256 string `json:"sha256,omitempty"`
		SHA512 string `json:"sha512,omitempty"`
		Rev    string `json:"rev,omitempty"`
	} `json:"source,omitempty"`
}

// Program is a tool inside a pack. Check holds arguments that make it start
// and stop at once, to see that it works on this computer.
type Program struct {
	Path    string   `json:"path"`
	Version string   `json:"version"`
	Env     []string `json:"env,omitempty"` // {pack} stands for the pack's folder
	Check   []string `json:"check,omitempty"`
	Says    string   `json:"says,omitempty"` // what Check prints, for programs that do not exit with 0
}

type entry struct {
	Path  string `json:"p"`
	Size  int64  `json:"s,omitempty"`
	Hash  string `json:"h,omitempty"`
	Exec  int    `json:"x,omitempty"`
	Link  string `json:"l,omitempty"`
	Reloc string `json:"r,omitempty"`    // how paths inside are changed: bin, text or octave
	From  string `json:"from,omitempty"` // the pack that has the same file
	Same  string `json:"same,omitempty"` // the path of the same file
}

// Manifest describes a pack.
type Manifest struct {
	Format     string             `json:"format"`
	Name       string             `json:"name"`
	Version    string             `json:"version"`
	Title      string             `json:"title"`
	Summary    string             `json:"summary"`
	Arch       string             `json:"arch"`
	Glibc      string             `json:"glibc,omitempty"`
	Requires   []string           `json:"requires"`
	Prefix     string             `json:"prefix"`
	Size       int64              `json:"size"`
	Tools      map[string]Program `json:"tools"`
	Modules    []string           `json:"modules,omitempty"`
	Components []Component        `json:"components"`
	Files      []entry            `json:"files,omitempty"`
}

// Installed is an unpacked pack.
type Installed struct {
	Manifest
	ID     string `json:"id"`
	Dir    string `json:"-"`
	Active bool   `json:"-"` // the version that Crimson uses
}

// Status is what the pack list shows.
type Status struct {
	Name      string   `json:"name"`
	Title     string   `json:"title"`
	Summary   string   `json:"summary"`
	Version   string   `json:"version"`
	State     string   `json:"state"`
	Installed string   `json:"installed,omitempty"` // the version in use, when it is another one
	Path      string   `json:"path,omitempty"`
	File      string   `json:"file,omitempty"`
	Packed    int64    `json:"packed_bytes"`
	Unpacked  int64    `json:"installed_bytes"`
	Requires  []string `json:"requires,omitempty"`
	Tools     []string `json:"tools"`
	Parts     int      `json:"components"`
	Licenses  []string `json:"licenses,omitempty"`
	Old       []string `json:"old_versions,omitempty"`
	Progress  *Step    `json:"progress,omitempty"`
	Problem   string   `json:"problem,omitempty"`
}

// The states of a pack.
const (
	StateInstalled  = "installed"
	StateAvailable  = "available"  // its file is here, not unpacked yet
	StateOutdated   = "outdated"   // another version is unpacked
	StateInstalling = "installing" // now
	StateMissing    = "missing"    // no file
)

// Step is how far an installation is.
type Step struct {
	Pack  string  `json:"pack"`
	Phase string  `json:"phase"`
	Done  float64 `json:"done"` // 0 to 1
}

// Store is the folder of unpacked packs.
type Store struct {
	Dir     string   // where packs are unpacked
	Sources []string // folders searched for pack files
	known   map[string]Known

	mu       sync.Mutex
	cache    []Installed
	stamp    [2]time.Time
	cached   bool
	progress map[string]*Step
	problem  map[string]string
}

// Open returns the store of this user: $CRIMSON_PACKS, or
// ~/.local/share/crimson/packs. Pack files are looked for in packs/ beside the
// program.
func Open() *Store {
	s := &Store{Dir: os.Getenv("CRIMSON_PACKS"), known: map[string]Known{}, progress: map[string]*Step{}, problem: map[string]string{}}
	if s.Dir == "" {
		base := os.Getenv("XDG_DATA_HOME")
		if home, err := os.UserHomeDir(); base == "" && err == nil {
			base = filepath.Join(home, ".local", "share")
		}
		if filepath.IsAbs(base) {
			s.Dir = filepath.Join(base, "crimson", "packs")
		}
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		s.Sources = []string{filepath.Join(filepath.Dir(exe), "packs")}
	}
	if err := json.Unmarshal(knownJSON, &s.known); err != nil {
		panic("known.json: " + err.Error())
	}
	for n, k := range s.known {
		k.Name = n
		s.known[n] = k
	}
	return s
}

// Names lists the packs of this Crimson, those that others need first.
func (s *Store) Names() []string {
	var out []string
	var add func(string)
	add = func(n string) {
		k, ok := s.known[n]
		if !ok || slices.Contains(out, n) {
			return
		}
		for _, r := range k.Requires {
			add(r)
		}
		out = append(out, n)
	}
	names := make([]string, 0, len(s.known))
	for n := range s.known {
		names = append(names, n)
	}
	slices.Sort(names)
	add("core")
	for _, n := range names {
		add(n)
	}
	return out
}

func (s *Store) activeFile() string { return filepath.Join(s.Dir, "active.json") }

func modTime(p string) time.Time {
	if st, err := os.Stat(p); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}

// List returns the unpacked packs. It reads small files only, and only after
// something changed, so it is cheap at every start and every lookup.
func (s *Store) List() []Installed {
	if s == nil || s.Dir == "" {
		return nil
	}
	stamp := [2]time.Time{modTime(s.Dir), modTime(s.activeFile())}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached && stamp == s.stamp {
		return s.cache
	}
	active := map[string]string{}
	_ = jsonx.ReadFile(s.activeFile(), &active)
	dirs, _ := os.ReadDir(s.Dir)
	s.cache = nil
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		p := Installed{Dir: filepath.Join(s.Dir, d.Name())}
		if jsonx.ReadFile(filepath.Join(p.Dir, infoFile), &p) != nil || p.Format != format || p.Name == "" {
			continue
		}
		p.Active = active[p.Name] == d.Name()
		s.cache = append(s.cache, p)
	}
	s.stamp, s.cached = stamp, true
	return s.cache
}

func (s *Store) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cached = false
}

func (s *Store) active(name string) *Installed {
	for _, p := range s.List() {
		if p.Name == name && p.Active {
			return &p
		}
	}
	return nil
}

// Tool finds a program in the packs: its path, version and environment.
func (s *Store) Tool(id string) (path, version string, env []string, ok bool) {
	for _, p := range s.List() {
		t, has := p.Tools[id]
		if !p.Active || !has {
			continue
		}
		path = filepath.Join(p.Dir, filepath.FromSlash(t.Path))
		if st, err := os.Stat(path); err != nil || st.IsDir() {
			continue
		}
		for _, e := range t.Env {
			env = append(env, strings.ReplaceAll(e, "{pack}", p.Dir))
		}
		return path, t.Version, env, true
	}
	return "", "", nil, false
}

// Python finds the packs' interpreter when it has every module.
func (s *Store) Python(modules []string) (path, version string, ok bool) {
	for _, p := range s.List() {
		t, has := p.Tools["python"]
		if !p.Active || !has || slices.ContainsFunc(modules, func(m string) bool {
			root, _, _ := strings.Cut(m, ".")
			return !slices.Contains(p.Modules, root)
		}) {
			continue
		}
		path = filepath.Join(p.Dir, filepath.FromSlash(t.Path))
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path, t.Version, true
		}
	}
	return "", "", false
}

// Providing names the pack that has a tool, for the hint when it is missing.
func (s *Store) Providing(tool string) (Known, bool) {
	if s == nil {
		return Known{}, false
	}
	for _, n := range s.Names() {
		if k := s.known[n]; slices.Contains(k.Tools, tool) {
			return k, true
		}
	}
	return Known{}, false
}

// Statuses lists every pack of this Crimson and how it stands.
func (s *Store) Statuses() []Status {
	list := s.List()
	var out []Status
	for _, n := range s.Names() {
		k := s.known[n]
		st := Status{Name: n, Title: k.Title, Summary: k.Summary, Version: k.Version, Packed: k.Packed, Unpacked: k.Unpacked, Requires: k.Requires, Tools: k.Tools, Parts: k.Components, State: StateMissing}
		if f, err := s.find(k, ""); err == nil {
			st.State, st.File = StateAvailable, f
		}
		for _, p := range list {
			switch {
			case p.Name != n:
			case p.Active:
				st.Path, st.Licenses = p.Dir, licenses(p.Components)
				if p.ID == k.ID {
					st.State = StateInstalled
				} else {
					st.State, st.Installed = StateOutdated, p.Version+" ("+p.ID[:8]+")"
				}
			default:
				st.Old = append(st.Old, filepath.Base(p.Dir))
			}
		}
		s.mu.Lock()
		if p := s.progress[n]; p != nil {
			c := *p
			st.State, st.Progress = StateInstalling, &c
		}
		st.Problem = s.problem[n]
		s.mu.Unlock()
		out = append(out, st)
	}
	return out
}

func licenses(parts []Component) []string {
	var out []string
	for _, c := range parts {
		if c.License != "" && !slices.Contains(out, c.License) {
			out = append(out, c.License)
		}
	}
	slices.Sort(out)
	return out
}

// Manifest returns what an unpacked pack says about itself, without its files.
func (s *Store) Manifest(name string) (*Installed, error) {
	if p := s.active(name); p != nil {
		return p, nil
	}
	return nil, s.unknown(name)
}

func (s *Store) unknown(name string) error {
	if k, ok := s.known[name]; ok {
		return fmt.Errorf("the %s pack is not installed", k.Name)
	}
	return fmt.Errorf("there is no pack %q; this Crimson knows %s", name, strings.Join(s.Names(), ", "))
}

// find returns the file of a pack, looking in from, when given, and then
// beside the program.
func (s *Store) find(k Known, from string) (string, error) {
	dirs := slices.Clone(s.Sources)
	if from != "" {
		if st, err := os.Stat(from); err != nil {
			return "", fmt.Errorf("the folder for packs cannot be read: %w", err)
		} else if !st.IsDir() {
			from = filepath.Dir(from)
		}
		dirs = []string{from, filepath.Join(from, "packs")}
	}
	for _, d := range dirs {
		p := filepath.Join(d, k.File)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", &NotHereError{Pack: k.Name, File: k.File, Dirs: dirs}
}

// NotHereError says that a pack's file is in none of the folders.
type NotHereError struct {
	Pack, File string
	Dirs       []string
}

func (e *NotHereError) Error() string {
	return fmt.Sprintf("the file of the %s pack, %s, is not in %s. It is part of the complete Crimson package: name the folder that holds it", e.Pack, e.File, strings.Join(e.Dirs, " or "))
}

// Remove deletes an unpacked pack: every version, or the one folder named.
func (s *Store) Remove(name, version string) ([]string, error) {
	unlock, err := s.lock(nil)
	if err != nil {
		return nil, err
	}
	defer unlock()
	s.forget()
	list := s.List()
	chosen := func(p Installed) bool { return p.Name == name && (version == "" || version == filepath.Base(p.Dir)) }
	for _, p := range list {
		for _, q := range list {
			if chosen(p) && p.Active && q.Active && slices.Contains(q.Requires, name) {
				return nil, fmt.Errorf("the %s pack needs %s: remove %s first", q.Name, name, q.Name)
			}
		}
	}
	var gone []string
	for _, p := range list {
		if !chosen(p) {
			continue
		}
		if p.Active {
			if err := s.activate(name, ""); err != nil {
				return nil, err
			}
		}
		if err := s.discard(p.Dir); err != nil {
			return gone, err
		}
		gone = append(gone, filepath.Base(p.Dir))
	}
	s.forget()
	if len(gone) == 0 {
		if version != "" {
			return nil, fmt.Errorf("there is no folder %s of the %s pack", version, name)
		}
		return nil, s.unknown(name)
	}
	return gone, nil
}

// Prune deletes the versions that are no longer used.
func (s *Store) Prune() ([]string, error) {
	var gone []string
	for _, p := range s.List() {
		if s.active(p.Name) == nil || p.Active {
			continue
		}
		g, err := s.Remove(p.Name, filepath.Base(p.Dir))
		gone = append(gone, g...)
		if err != nil {
			return gone, err
		}
	}
	return gone, nil
}

// discard takes a folder out of sight before deleting it, so that a crash
// halfway never leaves something that looks like a pack.
func (s *Store) discard(dir string) error {
	tmp := filepath.Join(s.Dir, ".old-"+filepath.Base(dir))
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.Rename(dir, tmp); err != nil {
		return err
	}
	return os.RemoveAll(tmp)
}

func (s *Store) activate(name, folder string) error {
	active := map[string]string{}
	if err := jsonx.ReadFile(s.activeFile(), &active); err != nil && !errors.Is(err, os.ErrNotExist) {
		active = map[string]string{} // damaged: the packs themselves are intact, and setup names them again
	}
	if folder == "" {
		delete(active, name)
	} else {
		active[name] = folder
	}
	defer s.forget()
	return jsonx.WriteFile(s.activeFile(), active, 0o644)
}

var safeDir = regexp.MustCompile(`^/[A-Za-z0-9_./+@~,=%-]*$`)

// Here lists the packs whose files are in from, or beside the program.
func (s *Store) Here(from string) []string {
	var out []string
	for _, n := range s.Names() {
		if _, err := s.find(s.known[n], from); err == nil {
			out = append(out, n)
		}
	}
	return out
}
