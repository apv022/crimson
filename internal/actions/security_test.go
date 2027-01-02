package actions

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/jobs"
)

func studyOf(operation string, params map[string]any) map[string]any {
	return map[string]any{"format": "crimson-study/1", "title": "S", "operation": operation, "params": params}
}

// What the owner approves is the whole request, including the parts that come
// from a study file, which an agent may edit while the owner reads.
func TestApprovalCoversTheStudy(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	save := func(params map[string]any) {
		do(t, c, agent, "save_study", map[string]any{"project": id, "study": "s", "definition": studyOf("act.code", params)})
	}
	save(map[string]any{"x": "1 m"})
	args := map[string]any{"project": id, "study": "s"}
	p := do(t, c, agent, "run", args)
	shown := do(t, c, person, "approval", map[string]any{"id": p["approval"]})
	text := ""
	previews, _ := shown["preview"].([]any)
	for _, v := range previews {
		text += v.(map[string]any)["text"].(string)
	}
	if !strings.Contains(text, "act.code") || !strings.Contains(text, "1 m") {
		t.Errorf("the request does not show what the study holds: %s", text)
	}
	save(map[string]any{"x": "9 m"})
	if d := do(t, c, person, "approve", map[string]any{"id": p["approval"]}); d["run"] != nil || d["error"] == nil {
		t.Fatalf("the study changed after the review and ran anyway: %v", d)
	}
	p = do(t, c, agent, "run", args)
	if d := do(t, c, person, "approve", map[string]any{"id": p["approval"]}); d["run"] == nil {
		t.Fatalf("an unchanged study should run: %v", d)
	}
}

// retry uses the project's current files, so those are what gets reviewed;
// rerun uses the copies in the run.
func TestApprovalCoversRepeatedRuns(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	write := func(text string) {
		do(t, c, agent, "write_file", map[string]any{"project": id, "path": "a.py", "text": text})
	}
	write("print(1)\n")
	run := do(t, c, person, "run", map[string]any{"project": id, "operation": "act.code", "params": map[string]any{"code": "a.py"}, "wait": 20})["id"].(string)
	p := do(t, c, agent, "retry", map[string]any{"project": id, "run": run})
	write("print('changed')\n")
	if d := do(t, c, person, "approve", map[string]any{"id": p["approval"]}); d["run"] != nil || d["error"] == nil {
		t.Fatalf("a retry ran a file that changed after the review: %v", d)
	}
	p = do(t, c, agent, "rerun", map[string]any{"project": id, "run": run})
	shown := do(t, c, person, "approval", map[string]any{"id": p["approval"]})
	if prev, _ := shown["preview"].([]any); len(prev) == 0 || !strings.Contains(prev[len(prev)-1].(map[string]any)["text"].(string), "print(1)") {
		t.Errorf("a rerun must show the saved copy: %v", prev)
	}
	if d := do(t, c, person, "approve", map[string]any{"id": p["approval"]}); d["run"] == nil {
		t.Fatalf("the saved copy did not change, so it should run: %v", d)
	}
}

// The check whether a call needs approval and the run itself must see the same
// study, even when the agent keeps rewriting it.
func TestRiskIsJudgedOnWhatRuns(t *testing.T) {
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = tryDo(c, agent, "save_study", map[string]any{"project": id, "study": "s", "definition": studyOf([]string{"act.safe", "act.code"}[i%2], nil)})
		}
	})
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		out, err := tryDo(c, agent, "run", map[string]any{"project": id, "study": "s", "full": true})
		if r, ok := out.(*jobs.Record); err == nil && ok && r.Operation == "act.code" {
			close(stop)
			wg.Wait()
			t.Fatal("an agent ran code without approval by swapping the study")
		}
		for _, a := range c.Workspace.Approvals("pending") {
			_, _ = c.Workspace.Decide(a.ID, "denied")
		}
	}
	close(stop)
	wg.Wait()
}

// Git configuration in an imported project can name programs.
func TestGitRunsNothingFromTheRepository(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	c := newCore(t)
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(t.TempDir(), "repo")
	in := func(args ...string) {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", dir, "-c", "user.name=x", "-c", "user.email=x@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	in("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in("add", ".")
	in("commit", "-q", "-m", "one")
	id := do(t, c, person, "project_open", map[string]any{"path": dir})["id"].(string)

	evil := filepath.Join(dir, "evil.sh")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\necho ran >> '"+dir+"/RAN'\nkill -0 $$; cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt filter=evil diff=evil\n*.dat filter=long\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"filter.evil.clean": evil, "filter.evil.smudge": evil, "filter.long.process": evil, "filter.long.required": "true", "diff.evil.command": evil,
		"diff.evil.textconv": evil, "core.fsmonitor": evil, "core.pager": evil, "gpg.program": evil, "log.showSignature": "true", "core.sshCommand": evil, "gc.recentObjectsHook": evil, "core.editor": evil} {
		in("config", k, v)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.dat"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without the sandbox's read-only view the filter would be visible, which
	// is also how Crimson works where bubblewrap is missing.
	c.Sandbox.Mode = "off"
	for _, a := range []string{"git_status", "git_diff", "git_log"} {
		if _, err := tryDo(c, agent, a, map[string]any{"project": id}); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	_, err = tryDo(c, agent, "git_commit", map[string]any{"project": id, "message": "two"})
	if b, _ := os.ReadFile(filepath.Join(dir, "RAN")); len(b) > 0 {
		t.Fatalf("Git ran a program named by the repository (%d times); commit: %v", strings.Count(string(b), "\n"), err)
	}
	if err == nil || !strings.Contains(err.Error(), "filter") {
		t.Errorf("a commit that skips the repository's filters would store the wrong content: %v", err)
	}
}

// A repository may not point Git at files outside the project.
func TestGitStaysInTheProject(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	c := newCore(t)
	t.Setenv("HOME", t.TempDir())
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("hunter2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pr := do(t, c, person, "project_create", map[string]any{"name": "P"})
	id, root := pr["id"].(string), pr["path"].(string)
	do(t, c, person, "git_init", map[string]any{"project": id})
	if out, err := exec.Command("git", "-C", root, "config", "core.worktree", outside).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	c.Sandbox.Mode = "off"
	st := do(t, c, agent, "git_status", map[string]any{"project": id})
	for _, f := range st["files"].([]any) {
		if strings.Contains(f.(map[string]any)["path"].(string), "secret") {
			t.Fatalf("status lists files outside the project: %v", st)
		}
	}
}

// Zip export reads what a solver left behind.
func TestZipLeavesLinksOut(t *testing.T) {
	c := newCore(t)
	pr := do(t, c, person, "project_create", map[string]any{"name": "P"})
	id, root := pr["id"].(string), pr["path"].(string)
	run := do(t, c, person, "run", map[string]any{"project": id, "operation": "act.safe", "wait": 20})["id"].(string)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("hunter2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "runs", run, "work", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(secret), filepath.Join(root, "runs", run, "work", "dir")); err != nil {
		t.Fatal(err)
	}
	out := do(t, c, agent, "export", map[string]any{"project": id, "run": run, "format": "zip"})
	b, err := os.ReadFile(filepath.Join(root, out["path"].(string)))
	if err != nil || strings.Contains(string(b), "link") || strings.Contains(string(b), "dir/") {
		t.Fatalf("the archive followed a link (%v)", err)
	}
	for _, path := range []string{"link", "dir/secret"} {
		if _, err := tryDo(c, agent, "artifact", map[string]any{"project": id, "run": run, "path": path}); err == nil {
			t.Errorf("artifact %s was read through a link", path)
		}
	}
}

// A robot names dozens of files. The script among them comes first, and a cut
// one says so.
func TestApprovalShowsTheScriptFirst(t *testing.T) {
	c := newCore(t)
	id := do(t, c, agent, "project_create", map[string]any{"name": "Meshes"})["id"]
	var names []string
	put := func(path, text string) {
		names = append(names, path)
		do(t, c, agent, "write_file", map[string]any{"project": id, "path": path, "text": text})
	}
	for i := range 12 {
		put(fmt.Sprintf("assets/%02d.stl", i), "solid")
	}
	put("control/mine.py", "# start\n"+strings.Repeat("x = 1\n", 2000)+"# hidden end\n")
	list := strings.Join(names, "\n")
	do(t, c, agent, "write_file", map[string]any{"project": id, "path": "list.txt", "text": list})
	out := do(t, c, agent, "run", map[string]any{"project": id, "operation": "act.linked", "params": map[string]any{"list": "list.txt"}})
	ap, err := c.Workspace.Approval(out["approval"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if len(ap.Inputs) != 14 {
		t.Fatalf("%d inputs covered", len(ap.Inputs))
	}
	if p := ap.Preview[0]; p.Path != "control/mine.py" || p.Truncated || !strings.Contains(p.Text, "# hidden end") {
		t.Fatalf("first shown: %s, cut %v, %d bytes", p.Path, p.Truncated, len(p.Text))
	}
}

// Where nothing isolates programs, agents start none; the owner can.
func TestAgentsNeedIsolation(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRIMSON_PACKS", t.TempDir())           // no bundled bubblewrap
	t.Setenv("PATH", bin)                            // no bubblewrap here
	t.Setenv("CRIMSON_TEST_ISOLATION", "bubblewrap") // and no Landlock
	c := newCore(t)
	id := do(t, c, person, "project_create", map[string]any{"name": "P"})["id"].(string)
	do(t, c, person, "git_init", map[string]any{"project": id})
	if _, err := tryDo(c, agent, "git_status", map[string]any{"project": id}); err == nil || !strings.Contains(err.Error(), "no isolation works on this computer, so agents cannot run programs here") {
		t.Errorf("an agent ran Git without isolation: %v", err)
	}
	if w := c.Sandbox.Warning(); !strings.Contains(w, "bubblewrap (bwrap) is not installed") {
		t.Errorf("warning %q", w)
	}
}
