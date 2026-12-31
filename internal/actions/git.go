package actions

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
// with hooks, external diff drivers and file system monitors switched off.
func (c *Core) git(ctx context.Context, p *project.Project, write bool, env []string, args ...string) (string, error) {
	t, err := c.Tools.Find("git")
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(filepath.Join(p.Root, ".git")); err != nil && args[0] != "init" {
		return "", Errorf("not_found", "there is no Git repository in this project (use git_init)")
	}
	full := append([]string{"--no-pager", "--no-optional-locks",
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.quotePath=false",
		"-c", "diff.external=", "-c", "safe.directory=" + p.Root, "-c", "commit.gpgsign=false"}, args...)
	scratch, err := os.MkdirTemp("", "crimson-git-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	var out, errOut bytes.Buffer
	cmd := sandbox.Cmd{Path: t.Path, Args: append([]string{"-C", p.Root}, full...), Dir: scratch,
		Env:    append([]string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(p.Root), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}, env...),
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
	register(&Action{Name: "git_status", Summary: "The project's branch and changed files.", Params: schema.Obj(projectParam), Quiet: true,
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			out, err := c.Core.git(c.Ctx, p, false, nil, "status", "--porcelain=v1", "-b", "--untracked-files=all")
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

	register(&Action{Name: "git_diff", Summary: "Uncommitted changes, optionally for one file.", Quiet: true,
		Params: schema.Obj(projectParam, schema.F("path", schema.Str("File")), schema.F("staged", schema.Bool("Only staged changes"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			args := []string{"diff", "--no-ext-diff", "--no-textconv", "--stat", "--patch"}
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

	register(&Action{Name: "git_log", Summary: "Recent commits.", Quiet: true,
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

	register(&Action{Name: "git_init", Effect: Write, Summary: "Start a Git repository in the project.", Params: schema.Obj(projectParam),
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
		Params: schema.Obj(projectParam, schema.R("message", schema.Str("Message")), schema.F("paths", schema.ArrayOf("Files", schema.Str("Path")))),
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
