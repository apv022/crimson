package actions

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/study"
)

// MigrationReport says what migrate added, or would add.
type MigrationReport struct {
	DryRun  bool     `json:"dryRun,omitempty"`
	Added   []string `json:"added"`
	Skipped []string `json:"skipped,omitempty"`
}

var notID = regexp.MustCompile(`[^a-z0-9]+`)

// Migrate makes an older or plain folder a full project. It only adds files.
func Migrate(p *project.Project, dry bool) (*MigrationReport, error) {
	rep := &MigrationReport{DryRun: dry, Added: []string{}}
	if _, err := p.Resolve(project.ManifestName, false); errors.Is(err, fs.ErrNotExist) {
		rep.Added = append(rep.Added, project.ManifestName)
		if !dry {
			if _, err := project.Create(p.Root, p.Name, ""); err != nil {
				return nil, err
			}
		}
	}
	tree, truncated, err := p.Tree()
	if err != nil {
		return nil, err
	}
	if truncated {
		rep.Skipped = append(rep.Skipped, "the folder is too large to scan completely")
	}
	var files []string
	var walk func(e *project.Entry)
	walk = func(e *project.Entry) {
		if !e.Dir {
			if !strings.HasPrefix(e.Path, "studies/") {
				files = append(files, e.Path)
			}
			return
		}
		for _, c := range e.Children {
			walk(c)
		}
	}
	walk(tree)
	for _, rel := range files {
		for _, m := range study.Migrators() {
			if !m.Match(rel) {
				continue
			}
			data, err := p.ReadBytes(rel, 4<<20)
			if err != nil {
				rep.Skipped = append(rep.Skipped, rel+": "+err.Error())
				break
			}
			s, err := m.Convert(rel, data)
			if err != nil {
				rep.Skipped = append(rep.Skipped, rel+": "+err.Error())
				break
			}
			if s == nil {
				continue
			}
			base := path.Base(rel)
			if i := strings.IndexByte(base, '.'); i > 0 {
				base = base[:i]
			}
			id := strings.Trim(notID.ReplaceAllString(strings.ToLower(base), "-"), "-")
			if id == "" {
				id = "study"
			}
			target, err := study.PathFor(id)
			if err != nil {
				rep.Skipped = append(rep.Skipped, rel+": "+err.Error())
				break
			}
			if _, err := p.Resolve(target, false); !errors.Is(err, os.ErrNotExist) {
				rep.Skipped = append(rep.Skipped, rel+": "+target+" already exists")
				break
			}
			rep.Added = append(rep.Added, target)
			if !dry {
				if err := study.Save(p, id, s); err != nil {
					return nil, err
				}
			}
			break
		}
	}
	return rep, nil
}
