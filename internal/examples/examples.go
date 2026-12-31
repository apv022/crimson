// Package examples lists and copies the example projects built into Crimson.
package examples

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/apv022/crimson"
)

// Info describes one example.
type Info struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Domain      string   `json:"domain,omitempty"`
	Needs       []string `json:"needs,omitempty"`
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// List returns the examples sorted by id.
func List() []Info {
	root := crimson.Examples()
	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		return []Info{}
	}
	out := []Info{}
	for _, e := range entries {
		if !e.IsDir() || !idRe.MatchString(e.Name()) {
			continue
		}
		b, err := fs.ReadFile(root, e.Name()+"/crimson.json")
		if err != nil {
			continue
		}
		var m struct {
			Name, Description string
			Example           struct {
				Domain string
				Needs  []string
			}
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		out = append(out, Info{ID: e.Name(), Name: m.Name, Description: m.Description, Domain: m.Example.Domain, Needs: m.Example.Needs})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Copy writes an example into dir, never replacing an existing file.
func Copy(id, dir string) error {
	root := crimson.Examples()
	if !idRe.MatchString(id) {
		return fmt.Errorf("there is no example %q", id)
	}
	if _, err := fs.Stat(root, id+"/crimson.json"); err != nil {
		return fmt.Errorf("there is no example %q", id)
	}
	return fs.WalkDir(root, id, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(id, filepath.FromSlash(path))
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := fs.ReadFile(root, path)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.Write(b); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}
