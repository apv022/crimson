// Package project models a Crimson project: a plain folder of scripts,
// scenes, circuits, data, exports and run history, plus a small manifest.
//
// Opening a project only reads files. Nothing in this package executes
// anything that lives inside the project.
package project

import (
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
)

// ManifestName is the file that marks a folder as a Crimson project.
const ManifestName = "crimson.json"

// MaxTextBytes caps file reads and writes made through the workbench.
const MaxTextBytes = 4 << 20

// StandardFolders are created for new projects and on first save.
var StandardFolders = []string{"scripts", "scenes", "circuits", "data", "exports", "runs"}

// Manifest is the optional crimson.json at a project root.
type Manifest struct {
	Format      string `json:"format"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Created     string `json:"created,omitempty"`
}

// Project is an opened project folder.
type Project struct {
	Root     string   `json:"root"`
	Name     string   `json:"name"`
	Manifest Manifest `json:"manifest"`
	Legacy   bool     `json:"legacy"` // folder had no crimson.json (e.g. an old prototype project)
}

// Open reads a project folder without modifying or executing anything in it.
func Open(dir string) (*Project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	p := &Project{Root: root, Name: filepath.Base(root)}
	data, err := os.ReadFile(filepath.Join(root, ManifestName))
	switch {
	case err == nil:
		if jerr := json.Unmarshal(data, &p.Manifest); jerr != nil {
			return nil, fmt.Errorf("crimson.json is not valid JSON: %w", jerr)
		}
		if p.Manifest.Name != "" {
			p.Name = p.Manifest.Name
		}
	case errors.Is(err, fs.ErrNotExist):
		p.Legacy = true
		p.Manifest = Manifest{Format: "crimson-project/1", Name: p.Name}
	default:
		return nil, err
	}
	return p, nil
}

// Create makes a new project folder with a manifest and the standard folders.
func Create(dir, name string) (*Project, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if name == "" {
		abs, _ := filepath.Abs(dir)
		name = filepath.Base(abs)
	}
	if _, err := os.Stat(filepath.Join(dir, ManifestName)); errors.Is(err, fs.ErrNotExist) {
		m := Manifest{Format: "crimson-project/1", Name: name, Created: time.Now().UTC().Format(time.RFC3339)}
		b, _ := json.MarshalIndent(m, "", "  ")
		if err := os.WriteFile(filepath.Join(dir, ManifestName), append(b, '\n'), 0o644); err != nil {
			return nil, err
		}
	}
	for _, f := range StandardFolders {
		if err := os.MkdirAll(filepath.Join(dir, f), 0o755); err != nil {
			return nil, err
		}
	}
	return Open(dir)
}

// Adopt writes a manifest into a legacy folder so it opens as a Crimson project.
func (p *Project) Adopt() error {
	if !p.Legacy {
		return nil
	}
	_, err := Create(p.Root, p.Name)
	if err == nil {
		p.Legacy = false
	}
	return err
}

// Resolve turns a project-relative path into an absolute path inside the
// root. It rejects absolute paths, "..", and symlinks anywhere on the path.
// When forWrite is true, missing parent folders are created.
func (p *Project) Resolve(rel string, forWrite bool) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("invalid path")
	}
	rel = filepath.ToSlash(rel)
	if rel == "" || strings.HasPrefix(rel, "/") || (len(rel) > 1 && rel[1] == ':') {
		return "", errors.New("project paths must be relative")
	}
	var parts []string
	for _, seg := range strings.Split(rel, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", errors.New("project paths cannot contain ..")
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return "", errors.New("empty path")
	}
	cur := p.Root
	for i, seg := range parts {
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) && forWrite {
			if i < len(parts)-1 {
				if err := os.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
					return "", err
				}
				continue
			}
			break
		}
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symbolic links are not followed in project paths")
		}
		if i < len(parts)-1 && !st.IsDir() {
			return "", errors.New("path goes through a file")
		}
	}
	return cur, nil
}

// ReadText reads a UTF-8 text file from the project.
func (p *Project) ReadText(rel string) (string, error) {
	path, err := p.Resolve(rel, false)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		return "", errors.New("that path is a folder")
	}
	if st.Size() > MaxTextBytes {
		return "", fmt.Errorf("file is larger than %d MB", MaxTextBytes>>20)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", errors.New("file is not UTF-8 text")
	}
	return string(b), nil
}

// WriteText atomically writes a text file inside the project.
func (p *Project) WriteText(rel, text string) error {
	if len(text) > MaxTextBytes {
		return fmt.Errorf("file is larger than %d MB", MaxTextBytes>>20)
	}
	path, err := p.Resolve(rel, true)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return errors.New("path is not a regular file")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crimson-save-*")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Entry is one node of the project tree.
type Entry struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Dir      bool     `json:"dir"`
	Kind     string   `json:"kind,omitempty"`
	Children []*Entry `json:"children,omitempty"`
}

var hiddenDirs = map[string]bool{".git": true, ".venv": true, "venv": true, "node_modules": true, "__pycache__": true, "runs": true, ".crimson": true}

// Tree lists the project for the sidebar. Run history is listed separately.
func (p *Project) Tree() (*Entry, error) {
	root := &Entry{Name: p.Name, Path: "", Dir: true}
	count := 0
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
			if strings.HasPrefix(name, ".") || it.Type()&os.ModeSymlink != 0 {
				continue
			}
			if count > 5000 {
				return nil
			}
			count++
			rel := name
			if e.Path != "" {
				rel = e.Path + "/" + name
			}
			child := &Entry{Name: name, Path: rel, Dir: it.IsDir()}
			if it.IsDir() {
				if hiddenDirs[name] {
					continue
				}
				if depth < 8 {
					if err := walk(filepath.Join(dir, name), child, depth+1); err != nil {
						continue
					}
				}
			} else {
				child.Kind = KindOf(name)
			}
			e.Children = append(e.Children, child)
		}
		return nil
	}
	return root, walk(p.Root, root, 0)
}

// KindOf classifies a file by name for the editor.
func KindOf(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".py"):
		return "python"
	case strings.HasSuffix(n, ".scene.json"), strings.HasSuffix(n, ".crimson-scene.json"):
		return "scene"
	case strings.HasSuffix(n, ".crimson-circuit.json"), strings.HasSuffix(n, ".circuit.json"):
		return "circuit"
	case strings.HasSuffix(n, ".cir"), strings.HasSuffix(n, ".sp"), strings.HasSuffix(n, ".spice"), strings.HasSuffix(n, ".net"):
		return "netlist"
	case strings.HasSuffix(n, ".csv"), strings.HasSuffix(n, ".tsv"):
		return "csv"
	case strings.HasSuffix(n, ".md"):
		return "markdown"
	case strings.HasSuffix(n, ".json"):
		return "json"
	case strings.HasSuffix(n, ".png"), strings.HasSuffix(n, ".svg"), strings.HasSuffix(n, ".jpg"), strings.HasSuffix(n, ".jpeg"), strings.HasSuffix(n, ".gif"), strings.HasSuffix(n, ".webp"):
		return "image"
	default:
		return "text"
	}
}
