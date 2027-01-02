package actions

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/apv022/crimson/internal/examples"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/workspace"
)

var projectParam = schema.R("project", schema.Str("Project").Doc("Project id, name or folder path (see the projects action)"))

var folderName = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)

// openArg opens the project named by the "project" argument.
func openArg(c *Call) (*project.Project, error) {
	p, _, err := c.Core.Workspace.ProjectAmong(str(c.Args, "project"), c.Core.among(c.Access))
	if err != nil {
		return nil, Errorf("not_found", "%v", err)
	}
	return p, nil
}

type projectInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Legacy    bool   `json:"legacy,omitempty"`
	AgentCode bool   `json:"agentCode,omitempty"`
}

func init() {
	register(&Action{Name: "projects", Summary: "List the projects Crimson knows, and example projects that can be created.",
		Returns: "{projects: [{id, name, path}], examples: [{id, description}]}",
		Run: func(c *Call) (any, error) {
			c.Core.adoptHome()
			list := []projectInfo{}
			for _, e := range c.Core.Workspace.Projects() {
				if may := c.Core.among(c.Access); may != nil && !may(e) {
					continue
				}
				p, err := project.Open(e.Path)
				if err != nil || p.ID != e.ID {
					continue
				}
				code := e.AgentCode || c.Access != nil && c.Access.CodeUnasked(p.ID)
				list = append(list, projectInfo{ID: p.ID, Name: p.Name, Path: p.Root, Legacy: p.Legacy, AgentCode: code})
			}
			return map[string]any{"projects": list, "examples": examples.List(), "home": c.Core.Workspace.ProjectHome}, nil
		}})

	register(&Action{Name: "project_create", Effect: Write,
		Summary: "Create a new project (optionally from an example) in the projects folder.",
		Returns: "{id, name, path}",
		Params: schema.Obj(
			schema.R("name", schema.Str("Name")),
			schema.F("example", schema.Str("Example id").Doc("See projects.examples; empty for a blank project")),
			schema.F("description", schema.Str("Description")),
			schema.F("path", schema.Str("Folder").Doc("Owner only; agents always create inside the projects folder")),
		),
		Run: func(c *Call) (any, error) {
			name := strings.TrimSpace(str(c.Args, "name"))
			if name == "" || len(name) > 80 {
				return nil, Errorf("bad_request", "give the project a name of at most 80 characters")
			}
			dir := str(c.Args, "path")
			if dir != "" && !c.Actor.IsPerson() {
				return nil, Errorf("forbidden", "agents create projects only inside the projects folder")
			}
			if c.Access != nil && c.Access.Limited {
				return nil, Errorf("forbidden", "the owner limited you to chosen projects, so you cannot add one; ask the owner to create it and to add it to yours")
			}
			if dir == "" {
				slug := strings.Trim(folderName.ReplaceAllString(name, "-"), " .-")
				if slug == "" {
					slug = "project"
				}
				dir = filepath.Join(c.Core.Workspace.ProjectHome, slug)
			}
			if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
				return nil, Errorf("conflict", "%s already exists and is not empty", dir)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			if ex := str(c.Args, "example"); ex != "" {
				if err := examples.Copy(ex, dir); err != nil {
					return nil, Errorf("bad_request", "%v", err)
				}
			}
			p, err := project.Create(dir, name, str(c.Args, "description"))
			if err != nil {
				return nil, err
			}
			if ex := str(c.Args, "example"); ex != "" {
				// The example ships its own manifest; keep the chosen name.
				if err := renameManifest(p, name); err != nil {
					return nil, err
				}
			}
			p, err = c.Core.OpenProject(p.Root)
			if err != nil {
				return nil, err
			}
			return projectInfo{ID: p.ID, Name: p.Name, Path: p.Root}, nil
		}})

	register(&Action{Name: "project_open", Effect: Write, Owner: true, Summary: "Open an existing folder as a project. Nothing in it runs.",
		Returns: "{id, name, path}",
		Params:  schema.Obj(schema.R("path", schema.Str("Folder").Doc("Its absolute path"))),
		Change: func(c *Call) ([]string, error) {
			path := str(c.Args, "path")
			if !filepath.IsAbs(path) {
				return nil, Errorf("bad_request", "path: give the absolute path of the folder")
			}
			// An agent is not told what there is on the computer; the owner reads it.
			real, err := project.Canonical(path)
			if err != nil {
				return []string{"Open " + path + " as a project", "There is no such folder, so this will fail"}, nil
			}
			c.Args["path"] = real
			lines := []string{"Open " + real + " as a project", "Agents that are not limited to other projects can then read and change all files in it"}
			if real != filepath.Clean(path) {
				lines = append(lines, "It was asked for as "+path+", which leads there")
			}
			if c.Core.Workspace.HoldsState(real) {
				lines = append(lines, "It holds Crimson's own state, so this will fail")
			}
			return lines, nil
		},
		Run: func(c *Call) (any, error) {
			if c.Reviewed != nil { // what was reviewed is the folder, not a link to it
				if real, err := project.Canonical(str(c.Args, "path")); err != nil || real != str(c.Args, "path") {
					return nil, Errorf("conflict", "there is no such folder, or it was replaced since the request")
				}
			}
			p, err := c.Core.OpenProject(str(c.Args, "path"))
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			return projectInfo{ID: p.ID, Name: p.Name, Path: p.Root, Legacy: p.Legacy}, nil
		}})

	register(&Action{Name: "project_forget", Effect: Write, Owner: true, Summary: "Remove a project from the list. Its files are kept.",
		Returns: "{forgotten}", Params: schema.Obj(projectParam),
		Change: func(c *Call) ([]string, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			return []string{"Remove " + p.Name + " (" + p.Root + ") from the list of projects", "Its files stay. Agents that were given this project lose it"}, nil
		},
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			return map[string]any{"forgotten": p.ID}, c.Core.Workspace.Forget(p.ID)
		}})

	register(&Action{Name: "project_trust", Effect: Write, Owner: true, Summary: "Choose whether all agents may run code in this project without asking. agent_set does it for one.",
		Returns: "{agentCode}",
		Params:  schema.Obj(projectParam, schema.R("agent_code", schema.Bool("Agents may run code"))),
		Change: func(c *Call) ([]string, error) {
			p, e, err := c.Core.Workspace.ProjectAmong(str(c.Args, "project"), c.Core.among(c.Access))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			on, _ := c.Args["agent_code"].(bool)
			return []string{fmt.Sprintf("Every agent may run code in %s (%s) without asking: %s → %s", p.Name, p.Root, yes(e.AgentCode), yes(on))}, nil
		},
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			on, _ := c.Args["agent_code"].(bool)
			return map[string]any{"agentCode": on}, c.Core.Workspace.SetAgentCode(p.ID, on)
		}})

	register(&Action{Name: "project", Summary: "One project: files, studies, recent runs, requirement status and open kernels.",
		Returns: "{studies, runs, requirements, problems}",
		Params:  schema.Obj(projectParam),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			_, _ = c.Core.Jobs.Recover(p)
			return c.Core.overview(p)
		}})

	register(&Action{Name: "files", Summary: "The project's file tree.",
		Returns: "{tree, truncated}", Params: schema.Obj(projectParam), Quiet: true,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			tree, truncated, err := p.Tree()
			return map[string]any{"tree": tree, "truncated": truncated}, err
		}})

	register(&Action{Name: "read_file", Summary: "Read a project file (text, or base64 for binary files), whole up to 8 MB. offset and limit read a part of a file of any size, version an earlier version from file_history.",
		Returns: "{path, text or base64, size, sha256}; of a part {size, next} when there is more", Quiet: true,
		Params: schema.Obj(projectParam, schema.R("path", schema.Str("Path")), schema.F("offset", schema.Int("First byte").AtLeast(0)), schema.F("limit", schema.Int("Bytes").Range(1, partLimit)),
			schema.F("version", schema.Str("Version").Doc("From file_history"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			path := str(c.Args, "path")
			offset, part := c.Args["offset"].(float64)
			limit, cut := c.Args["limit"].(float64)
			var b []byte
			switch id := str(c.Args, "version"); {
			case id != "" && (part || cut):
				return nil, Errorf("bad_request", "a version is read whole, without offset and limit")
			case id != "":
				var v workspace.Version
				v, b, err = c.Core.Workspace.VersionContent(p.ID, id)
				if err == nil && v.Path != cleaned(path) {
					err = Errorf("bad_request", "version %s is of %s", id, v.Path)
				}
			case part || cut:
				if !cut {
					limit = agentPart
				}
				var out map[string]any
				if out, err = readPart(p.Root, path, int64(offset), int64(limit)); err == nil {
					out["path"], out["kind"] = path, project.KindOf(path)
					return out, nil
				}
			default:
				b, err = p.ReadBytes(path, 8<<20)
			}
			if errors.Is(err, fs.ErrNotExist) {
				return nil, Errorf("not_found", "there is no file %q", path)
			}
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			out := map[string]any{"path": path, "kind": project.KindOf(path), "size": len(b), "sha256": sha(b)}
			if utf8.Valid(b) && !strings.ContainsRune(string(b), 0) {
				out["text"] = string(b)
			} else {
				out["base64"] = base64.StdEncoding.EncodeToString(b)
			}
			return out, nil
		}})

	register(&Action{Name: "write_file", Effect: Write, Summary: "Create or replace a project file. Run results cannot be written. What you replace stays in file_history.",
		Returns: "{path, size, sha256}",
		Params: schema.Obj(projectParam, schema.R("path", schema.Str("Path")),
			schema.F("text", schema.Str("Text")), schema.F("base64", schema.Str("Binary content, base64")),
			schema.F("create_only", schema.Bool("Fail if the file exists")),
			schema.F("if_sha256", schema.Str("Fail unless the file still has this SHA-256, as read_file gave it"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			path, data := str(c.Args, "path"), []byte(str(c.Args, "text"))
			if b := str(c.Args, "base64"); b != "" {
				if data, err = base64.StdEncoding.DecodeString(b); err != nil {
					return nil, Errorf("bad_request", "base64: %v", err)
				}
			}
			if only, _ := c.Args["create_only"].(bool); only {
				if _, err := p.Resolve(path, false); err == nil {
					return nil, Errorf("conflict", "%s already exists", path)
				}
			}
			writing.Lock()
			defer writing.Unlock()
			if want := str(c.Args, "if_sha256"); want != "" {
				// Two writers of one version: the second is told, and reads again.
				if now, err := p.ReadBytes(path, 8<<20); err != nil || sha(now) != want {
					return nil, Errorf("conflict", "%s was changed or removed by someone else since it was read; nothing was written", path)
				}
			}
			if old, err := p.ReadBytes(path, workspace.MaxVersionBytes); err != nil || sha(old) != sha(data) {
				if err := c.keep(p, cleaned(path)); err != nil {
					return nil, err
				}
			}
			if err := p.WriteBytes(path, data); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			c.wrote(p, cleaned(path))
			return map[string]any{"path": path, "size": len(data), "sha256": sha(data)}, nil
		}})

	register(&Action{Name: "delete_file", Effect: Destructive, Summary: "Delete a project file or empty folder.",
		Returns: "{deleted}, or {approval, status} while the owner has to agree",
		Params:  schema.Obj(projectParam, schema.R("path", schema.Str("Path"))),
		Change: func(c *Call) ([]string, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			path := str(c.Args, "path")
			f, st, err := openFile(p.Root, path)
			if err != nil {
				full, err := p.Resolve(path, false)
				if err != nil {
					return nil, Errorf("not_found", "there is no file %q", path)
				}
				if list, err := os.ReadDir(full); err != nil || len(list) > 0 {
					return nil, Errorf("bad_request", "%s is not a file or an empty folder", path)
				}
				return []string{"Delete the empty folder " + path}, nil
			}
			defer f.Close()
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				return nil, err
			}
			back := "Crimson keeps a copy, which file_restore puts back"
			if st.Size() > workspace.MaxVersionBytes {
				back = "It is too large for Crimson to keep a copy"
			}
			return []string{fmt.Sprintf("Delete %s, %d bytes, SHA-256 %x", path, st.Size(), h.Sum(nil)), back}, nil
		},
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			path := str(c.Args, "path")
			writing.Lock()
			defer writing.Unlock()
			// The owner agreed to lose a file that is too large to keep.
			if f, st, err := openFile(p.Root, path); err == nil {
				f.Close()
				if st.Size() <= workspace.MaxVersionBytes {
					if err := c.keep(p, cleaned(path)); err != nil {
						return nil, err
					}
				}
			}
			if err := p.Delete(path); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			c.wrote(p, cleaned(path))
			return map[string]any{"deleted": path}, nil
		}})

	register(&Action{Name: "studies", Summary: "List a project's studies (saved simulation configurations).",
		Returns: "a list of {id, title, operation, error}", Params: schema.Obj(projectParam), Quiet: true,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			return study.List(p)
		}})

	register(&Action{Name: "study", Summary: "Read one study.",
		Returns: "the study file, as save_study takes it", Params: schema.Obj(projectParam, schema.R("study", schema.Str("Study"))), Quiet: true,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			s, err := study.Load(p, str(c.Args, "study"))
			if err != nil {
				return nil, noStudy(p, err)
			}
			return s, nil
		}})

	register(&Action{Name: "save_study", Effect: Write, Summary: "Create or replace a study after checking it against its operation. What you replace stays in file_history.",
		Returns: "{path}; run it with run and its name",
		Params: schema.Obj(projectParam, schema.R("study", schema.Str("Study name")),
			schema.R("definition", studySchema())),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			b, err := json.Marshal(c.Args["definition"])
			if err != nil {
				return nil, err
			}
			s, err := study.Parse(b)
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			o, ok := op.Get(s.Operation)
			if !ok {
				return nil, noOperation(s.Operation)
			}
			if _, err := o.Spec().Params.ResolveObject(s.Params); err != nil {
				return nil, paramsError(c, o.Spec(), err)
			}
			if _, _, err := s.Validate(); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			rel, err := study.PathFor(str(c.Args, "study"))
			if err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			writing.Lock()
			defer writing.Unlock()
			if err := c.keep(p, rel); err != nil {
				return nil, err
			}
			if err := study.Save(p, str(c.Args, "study"), s); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			c.wrote(p, rel)
			return map[string]any{"path": rel}, nil
		}})

	register(&Action{Name: "migrate", Effect: Write, Summary: "Adopt an old or plain folder: add crimson.json and studies for old circuits and scenes. Existing files are never changed.",
		Returns: "{added, skipped}",
		Params:  schema.Obj(projectParam, schema.F("dry_run", schema.Bool("Only list what would be added"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			dry, _ := c.Args["dry_run"].(bool)
			return Migrate(p, dry)
		}})
}

var writing sync.Mutex

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// adoptHome registers projects found in the projects folder, so that the
// desktop app, the server and the Sol app on one machine show the same ones.
func (c *Core) adoptHome() {
	entries, err := os.ReadDir(c.Workspace.ProjectHome)
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(c.Workspace.ProjectHome, e.Name())
		if !e.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, project.ManifestName)); err != nil {
			continue
		}
		real, err := project.Canonical(dir)
		if err != nil {
			continue
		}
		if _, _, err := c.Workspace.Project(project.IDFor(real)); err != nil {
			_, _ = c.OpenProject(dir)
		}
	}
}

func renameManifest(p *project.Project, name string) error {
	path, err := safepath.Resolve(p.Root, project.ManifestName, false)
	if err != nil {
		return err
	}
	b, err := safepath.ReadRegular(path, 1<<20)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	m["name"] = name
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return p.WriteBytes(project.ManifestName, append(out, '\n'))
}

// toolNeeds lists what an operation needs and whether it is there.
func (c *Core) toolNeeds(spec op.Spec) []string { return c.Jobs.Missing(spec) }
