// Package project models a Crimson project: a plain, portable folder of
// source, models, data, requirements, study configurations, results, notes and
// reports, with a small manifest.
//
// Opening a project only reads files. Nothing here executes anything, and
// migrations only ever add files.
package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/safepath"
)

// ManifestName marks a folder as a Crimson project.
const ManifestName = "crimson.json"

// Format of manifests written now; "crimson-project/1" is still read.
const Format = "crimson-project/2"

// Limits for files read or written through the workbench.
const (
	MaxTextBytes = 4 << 20
	MaxFileBytes = 256 << 20
)

// Folders created for new projects.
var Folders = []string{"studies", "models", "data", "notes", "reports", "runs"}

// Manifest is crimson.json.
type Manifest struct {
	Format      string `json:"format"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Created     string `json:"created,omitempty"`
	Units       string `json:"units,omitempty"` // preferred display system: "si" (default) or "mm-N-s"
}

// Project is an opened folder.
type Project struct {
	ID       string   `json:"id"`
	Root     string   `json:"root"`
	Name     string   `json:"name"`
	Manifest Manifest `json:"manifest"`
	Legacy   bool     `json:"legacy"` // no crimson.json (a prototype or plain folder)
}

// IDFor derives a stable project id from its canonical path.
func IDFor(root string) string {
	sum := sha256.Sum256([]byte(root))
	return "p" + hex.EncodeToString(sum[:6])
}

// Canonical resolves a folder to its real absolute path.
func Canonical(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a folder", root)
	}
	return root, nil
}

// Open reads a project folder without modifying or executing anything in it.
func Open(dir string) (*Project, error) {
	root, err := Canonical(dir)
	if err != nil {
		return nil, err
	}
	p := &Project{ID: IDFor(root), Root: root, Name: filepath.Base(root)}
	data, err := safepath.ReadRegular(filepath.Join(root, ManifestName), 1<<20)
	switch {
	case err == nil:
		if jerr := json.Unmarshal(data, &p.Manifest); jerr != nil {
			return nil, fmt.Errorf("crimson.json is not valid JSON: %w", jerr)
		}
		if f := p.Manifest.Format; f != "" && !strings.HasPrefix(f, "crimson-project/") {
			return nil, fmt.Errorf("crimson.json has an unknown format %q", f)
		}
		if p.Manifest.Name != "" {
			p.Name = p.Manifest.Name
		}
	case errors.Is(err, fs.ErrNotExist):
		p.Legacy = true
		p.Manifest = Manifest{Format: Format, Name: p.Name}
	default:
		return nil, err
	}
	return p, nil
}

// Create makes a project folder with a manifest and the standard folders.
// Existing files are left alone.
func Create(dir, name, description string) (*Project, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if name == "" {
		abs, _ := filepath.Abs(dir)
		name = filepath.Base(abs)
	}
	manifest := filepath.Join(dir, ManifestName)
	if _, err := os.Lstat(manifest); errors.Is(err, fs.ErrNotExist) {
		m := Manifest{Format: Format, Name: name, Description: description, Created: time.Now().UTC().Format(time.RFC3339)}
		if err := jsonx.WriteFile(manifest, m, 0o644); err != nil {
			return nil, err
		}
	}
	for _, f := range Folders {
		if err := os.MkdirAll(filepath.Join(dir, f), 0o755); err != nil {
			return nil, err
		}
	}
	return Open(dir)
}

// Resolve turns a project-relative path into an absolute one, refusing
// anything that leaves the folder.
func (p *Project) Resolve(rel string, forWrite bool) (string, error) {
	return safepath.Resolve(p.Root, rel, forWrite)
}

// ReadText reads a UTF-8 text file.
func (p *Project) ReadText(rel string) (string, error) {
	path, err := p.Resolve(rel, false)
	if err != nil {
		return "", err
	}
	b, err := safepath.ReadRegular(path, MaxTextBytes)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", errors.New("file is not UTF-8 text")
	}
	return string(b), nil
}

// ReadBytes reads any project file up to limit.
func (p *Project) ReadBytes(rel string, limit int64) ([]byte, error) {
	path, err := p.Resolve(rel, false)
	if err != nil {
		return nil, err
	}
	return safepath.ReadRegular(path, limit)
}

// WriteBytes atomically writes a file inside the project.
func (p *Project) WriteBytes(rel string, data []byte) error {
	if len(data) > MaxFileBytes {
		return fmt.Errorf("file is larger than %d MB", MaxFileBytes>>20)
	}
	clean, err := safepath.Clean(rel)
	if err != nil {
		return err
	}
	if clean == "runs" || strings.HasPrefix(clean, "runs/") {
		return errors.New("run results are read-only")
	}
	if inRepository(clean) {
		return errors.New("version control folders cannot be written this way")
	}
	path, err := p.Resolve(clean, true)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return errors.New("path is not a regular file")
	}
	return jsonx.WriteBytes(path, data, 0o644)
}

// inRepository reports whether a path is inside a version control folder,
// whose config files and hooks can run programs.
func inRepository(clean string) bool {
	for _, seg := range strings.Split(clean, "/") {
		switch strings.ToLower(seg) {
		case ".git", ".hg", ".svn":
			return true
		}
	}
	return false
}

// Delete removes a file or an empty folder.
func (p *Project) Delete(rel string) error {
	clean, err := safepath.Clean(rel)
	if err != nil {
		return err
	}
	if clean == ManifestName || clean == "runs" || strings.HasPrefix(clean, "runs/") || inRepository(clean) {
		return fmt.Errorf("%s cannot be deleted this way", clean)
	}
	path, err := p.Resolve(clean, false)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Entry is one node of the project tree.
type Entry struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Dir      bool     `json:"dir"`
	Kind     string   `json:"kind,omitempty"`
	Size     int64    `json:"size,omitempty"`
	Children []*Entry `json:"children,omitempty"`
}

var hidden = map[string]bool{".git": true, ".venv": true, "venv": true, "node_modules": true, "__pycache__": true, ".crimson": true}

// MaxTreeEntries bounds the project tree sent to clients.
const MaxTreeEntries = 3000

// Tree lists the project. Run results are listed separately.
func (p *Project) Tree() (*Entry, bool, error) {
	root := &Entry{Name: p.Name, Dir: true}
	count, truncated := 0, false
	var walk func(dir string, e *Entry, depth int) error
	walk = func(dir string, e *Entry, depth int) error {
		items, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].IsDir() != items[j].IsDir() {
				return items[i].IsDir()
			}
			return strings.ToLower(items[i].Name()) < strings.ToLower(items[j].Name())
		})
		for _, it := range items {
			name := it.Name()
			if strings.HasPrefix(name, ".") || it.Type()&os.ModeSymlink != 0 || hidden[name] {
				continue
			}
			rel := name
			if e.Path != "" {
				rel = e.Path + "/" + name
			}
			if rel == "runs" {
				continue
			}
			if count >= MaxTreeEntries {
				truncated = true
				return nil
			}
			count++
			child := &Entry{Name: name, Path: rel, Dir: it.IsDir()}
			if it.IsDir() {
				if depth < 8 {
					if err := walk(filepath.Join(dir, name), child, depth+1); err != nil {
						continue
					}
				}
			} else {
				child.Kind = KindOf(rel)
				if info, err := it.Info(); err == nil {
					child.Size = info.Size()
				}
			}
			e.Children = append(e.Children, child)
		}
		return nil
	}
	err := walk(p.Root, root, 0)
	return root, truncated, err
}

var extensions = map[string]string{
	".py": "python", ".m": "octave", ".jl": "julia", ".mac": "maxima", ".c": "c", ".h": "c", ".cpp": "cpp",
	".cc": "cpp", ".hpp": "cpp", ".go": "go", ".rs": "rust", ".ino": "arduino", ".sh": "shell",
	".cir": "netlist", ".sp": "netlist", ".spice": "netlist", ".net": "netlist",
	".scad": "openscad", ".step": "step", ".stp": "step", ".stl": "stl", ".glb": "gltf", ".gltf": "gltf",
	".geo": "gmsh", ".inp": "calculix", ".mo": "modelica", ".fmu": "fmu", ".xml": "xml",
	".kicad_pcb": "kicad-pcb", ".kicad_sch": "kicad-sch", ".kicad_pro": "kicad",
	".csv": "csv", ".tsv": "csv", ".json": "json", ".md": "markdown", ".txt": "text", ".html": "html",
	".png": "image", ".svg": "image", ".jpg": "image", ".jpeg": "image", ".gif": "image", ".webp": "image",
}

// KindOf classifies a project-relative path for the editor and viewers.
func KindOf(rel string) string {
	n := strings.ToLower(rel)
	switch {
	case strings.HasPrefix(n, "studies/") && strings.HasSuffix(n, ".json"):
		return "study"
	case n == "requirements.json":
		return "requirements"
	case strings.HasSuffix(n, ".scene.json"), strings.HasSuffix(n, ".crimson-scene.json"):
		return "scene"
	case strings.HasSuffix(n, ".crimson-circuit.json"), strings.HasSuffix(n, ".circuit.json"):
		return "circuit"
	}
	if k, ok := extensions[filepath.Ext(n)]; ok {
		return k
	}
	return "text"
}
