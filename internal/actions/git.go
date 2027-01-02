package actions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{ID: "git", Name: "Git", Binaries: []string{"git"}, VersionArgs: []string{"--version"},
		VersionRe: `git version (\S+)`, License: "GPL-2.0", Homepage: "https://git-scm.com/",
		Domain: "programming", Install: map[string]string{"apt": "git", "pacman": "git"}})
}

// git runs one git command in the project, sandboxed and without network,
// with everything switched off that the repository's configuration could use to
// run a program or to look outside the project.
func (c *Core) git(ctx context.Context, p *project.Project, write bool, env []string, args ...string) (string, error) {
	t, err := c.Tools.Find("git")
	if err != nil {
		return "", err
	}
	full := []string{"-C", p.Root, "--no-pager", "--no-optional-locks"}
	set := [][2]string{{"core.hooksPath", "/dev/null"}, {"core.fsmonitor", "false"}, {"core.quotePath", "false"}, {"diff.external", ""},
		{"safe.directory", p.Root}, {"safe.bareRepository", "explicit"}, {"commit.gpgSign", "false"}, {"log.showSignature", "false"},
		{"gc.auto", "0"}, {"maintenance.auto", "false"}, {"protocol.allow", "never"}, {"submodule.recurse", "false"}}
	if args[0] != "init" {
		// A .git file or link names a repository elsewhere, and core.worktree
		// another folder; naming both keeps Git in the project.
		dir, err := p.Resolve(".git", false)
		if errors.Is(err, fs.ErrNotExist) {
			return "", Errorf("not_found", "there is no Git repository in this project (use git_init)")
		}
		if err != nil {
			return "", Errorf("bad_request", "%v", err)
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return "", Errorf("bad_request", "this project's repository is kept in another folder; use Git in a terminal")
		}
		full = append(full, "--git-dir="+dir, "--work-tree="+p.Root)
		if args[0] != "config" {
			filters, err := c.filters(ctx, p)
			if err != nil {
				return "", err
			}
			if write && len(filters) > 0 {
				return "", Errorf("bad_request", "this repository's own settings run filter programs on its files, which Crimson does not do; commit in a terminal")
			}
			for _, f := range filters {
				set = append(set, [2]string{f + ".clean", ""}, [2]string{f + ".smudge", ""}, [2]string{f + ".process", ""}, [2]string{f + ".required", "false"})
			}
		}
	}
	for i, kv := range set {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(set)))
	full = append(full, args...)
	scratch, err := os.MkdirTemp("", "crimson-git-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	var out, errOut bytes.Buffer
	cmd := sandbox.Cmd{Path: t.Path, Args: full, Dir: scratch,
		Env:    append([]string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(p.Root), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_EDITOR=true"}, env...),
		Stdout: &limited{w: &out, left: 1 << 20}, Stderr: &limited{w: &errOut, left: 8 << 10}}
	if write {
		cmd.Writable = []string{p.Root}
	} else {
		cmd.ReadOnly = []string{p.Root}
	}
	res, err := c.Sandbox.Run(ctx, cmd, sandbox.Limits{Timeout: time.Minute}, nil)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return "", errors.New("git: " + msg)
	}
	return out.String(), nil
}

// filters lists the content filters ("filter.lfs") that the repository's own
// configuration defines. Git runs their programs even to compare a file.
func (c *Core) filters(ctx context.Context, p *project.Project) ([]string, error) {
	out, err := c.git(ctx, p, false, nil, "config", "--includes", "--list", "--name-only", "-z")
	if err != nil {
		return nil, err
	}
	if len(out) >= 1<<20 { // cut short, so a filter could be missing
		return nil, Errorf("bad_request", "the repository's configuration is too large")
	}
	var found []string
	for _, k := range strings.Split(out, "\x00") {
		if i := strings.LastIndexByte(k, '.'); strings.HasPrefix(k, "filter.") && i > len("filter") && !slices.Contains(found, k[:i]) {
			found = append(found, k[:i])
		}
	}
	return found, nil
}

// identity reads the owner's Git name and email from their global settings.
func identity(ctx context.Context, git string) []string {
	get := func(key string) string {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, git, "config", "--global", "--get", key)
		cmd.Dir = string(filepath.Separator)
		b, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	var env []string
	if n := get("user.name"); n != "" {
		env = append(env, "GIT_AUTHOR_NAME="+n, "GIT_COMMITTER_NAME="+n)
	}
	if e := get("user.email"); e != "" {
		env = append(env, "GIT_AUTHOR_EMAIL="+e, "GIT_COMMITTER_EMAIL="+e)
	}
	return env
}

type limited struct {
	w    *bytes.Buffer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	if n := min(len(p), l.left); n > 0 {
		l.w.Write(p[:n])
		l.left -= n
	}
	return len(p), nil
}

type gitFile struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

func init() {
	register(&Action{Name: "git_status", Summary: "The project's branch and changed files.",
		Returns: "{branch, files: [{status, path}]}", Params: schema.Obj(projectParam), Quiet: true,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			out, err := c.Core.git(c.Ctx, p, false, nil, "status", "--porcelain=v1", "-b", "--untracked-files=all", "--ignore-submodules=all")
			if err != nil {
				return nil, err
			}
			branch, files := "", []gitFile{}
			for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
				if b, ok := strings.CutPrefix(line, "## "); ok {
					branch = b
					continue
				}
				if len(line) > 3 && len(files) < 2000 {
					files = append(files, gitFile{Status: strings.TrimSpace(line[:2]), Path: line[3:]})
				}
			}
			return map[string]any{"branch": branch, "files": files}, nil
		}})

	register(&Action{Name: "git_diff", Summary: "Uncommitted changes, optionally for one file.",
		Returns: "{diff}", Quiet: true,
		Params: schema.Obj(projectParam, schema.F("path", schema.Str("File")), schema.F("staged", schema.Bool("Only staged changes"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			args := []string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--stat", "--patch"}
			if s, _ := c.Args["staged"].(bool); s {
				args = append(args, "--cached")
			}
			args = append(args, "--")
			if path := str(c.Args, "path"); path != "" {
				args = append(args, ":(literal)"+path)
			}
			out, err := c.Core.git(c.Ctx, p, false, nil, args...)
			return map[string]any{"diff": out}, err
		}})

	register(&Action{Name: "git_log", Summary: "Recent commits.",
		Returns: "a list of {hash, author, time, subject}", Quiet: true,
		Params: schema.Obj(projectParam, schema.F("limit", schema.Int("Commits").With(30).Range(1, 500))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			out, err := c.Core.git(c.Ctx, p, false, nil, "log", "-n", itoa(int(c.Args["limit"].(float64))), "--format=%h%x09%an%x09%aI%x09%s")
			if err != nil {
				if strings.Contains(err.Error(), "does not have any commits") {
					return []any{}, nil
				}
				return nil, err
			}
			commits := []map[string]string{}
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				f := strings.SplitN(line, "\t", 4)
				if len(f) == 4 {
					commits = append(commits, map[string]string{"hash": f[0], "author": f[1], "time": f[2], "subject": f[3]})
				}
			}
			return commits, nil
		}})

	register(&Action{Name: "git_init", Effect: Write, Summary: "Start a Git repository in the project.",
		Returns: "{initialized}", Params: schema.Obj(projectParam),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			if _, err := os.Lstat(filepath.Join(p.Root, ".git")); err == nil {
				return nil, Errorf("conflict", "this project already has a repository")
			}
			_, err = c.Core.git(c.Ctx, p, true, nil, "init", "--quiet", "--initial-branch=main")
			return map[string]any{"initialized": true}, err
		}})

	register(&Action{Name: "git_commit", Effect: Write, Summary: "Commit changes (run results are left out unless named).",
		Returns: "{commit, output}",
		Params:  schema.Obj(projectParam, schema.R("message", schema.Str("Message")), schema.F("paths", schema.ArrayOf("Files", schema.Str("Path")))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			msg := strings.TrimSpace(str(c.Args, "message"))
			if msg == "" {
				return nil, Errorf("bad_request", "give a commit message")
			}
			t, err := c.Core.Tools.Find("git")
			if err != nil {
				return nil, err
			}
			env := identity(c.Ctx, t.Path)
			add := []string{"add", "-A", "--"}
			if list, ok := c.Args["paths"].([]any); ok && len(list) > 0 {
				for _, x := range list {
					add = append(add, ":(literal)"+x.(string))
				}
			} else {
				add = append(add, ".", ":(exclude)runs")
			}
			if _, err := c.Core.git(c.Ctx, p, true, env, add...); err != nil {
				return nil, err
			}
			out, err := c.Core.git(c.Ctx, p, true, env, "commit", "--quiet", "--no-verify", "-m", msg)
			if err != nil {
				return nil, err
			}
			head, _ := c.Core.git(c.Ctx, p, false, nil, "rev-parse", "--short", "HEAD")
			return map[string]any{"commit": strings.TrimSpace(head), "output": out}, nil
		}})
}

func itoa(n int) string { return strconv.Itoa(n) }
