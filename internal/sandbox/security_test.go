package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// each runs f with every isolation that works here. What may be missing on a
// computer is skipped aloud, not silently.
func each(t *testing.T, f func(t *testing.T, r *Runner)) {
	t.Helper()
	kinds := []string{bubblewrap, landlock}
	if only := os.Getenv(envIsolation); only != "" {
		kinds = []string{only}
	}
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			t.Setenv(envIsolation, kind)
			r := New(ModeAuto)
			if how, err := r.Isolated(); err != nil || how != kind {
				t.Skip("not usable here: ", err)
			}
			f(t, r)
		})
	}
}

func put(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// One step of a job can replace a program that the next step starts. A link
// there must not make its target's folder visible.
func TestProgramLinkDoesNotRevealItsTarget(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		secret := filepath.Join(t.TempDir(), "private")
		put(t, filepath.Join(secret, "run"), "#!/bin/sh\ncat "+filepath.Join(secret, "key")+"\n", 0o755)
		put(t, filepath.Join(secret, "key"), "hunter2", 0o600)
		dir := t.TempDir()
		if err := os.Symlink(filepath.Join(secret, "run"), filepath.Join(dir, "program")); err != nil {
			t.Fatal(err)
		}
		if res, out := run(t, r, Cmd{Path: filepath.Join(dir, "program"), Dir: dir}, Limits{}); strings.Contains(out, "hunter2") || res.ExitCode == 0 {
			t.Fatalf("a link in the working folder opened its target: %q", out)
		}
	})
}

// A working folder that turned into a link would be mounted writable.
func TestWorkingFolderMustNotBeALink(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		outside, dir := t.TempDir(), t.TempDir()
		link := filepath.Join(dir, "work")
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Run(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", "echo x > escaped"}, Dir: link}, Limits{}, nil); err == nil {
			t.Error("a linked working folder was accepted")
		}
		if _, err := os.Stat(filepath.Join(outside, "escaped")); err == nil {
			t.Fatal("the process wrote through the link")
		}
	})
}

// Tools installed in the user's home must not bring the home with them.
func TestHomeToolsDoNotRevealHome(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		state := filepath.Join(home, ".local", "state", "crimson")
		put(t, filepath.Join(state, "owner.key"), "crk_secret", 0o600)
		put(t, filepath.Join(home, ".ssh", "id"), "ssh_secret", 0o600)
		put(t, filepath.Join(home, ".local", "share", "keyrings", "k"), "ring_secret", 0o600)
		put(t, filepath.Join(home, ".cargo", "credentials.toml"), "cargo_secret", 0o600)
		put(t, filepath.Join(home, ".local", "lib", "tool", "data"), "needed", 0o644)
		script := "#!/bin/sh\ncd " + home + "; find . .local .local/lib .local/share .ssh .cargo -type f -exec cat {} +\necho started\n"
		for _, bin := range []string{"bin/tool", ".local/bin/tool", ".cargo/bin/tool", "tool"} {
			put(t, filepath.Join(home, bin), script, 0o755)
			_, out := run(t, r, Cmd{Path: filepath.Join(home, bin), Dir: t.TempDir()}, Limits{})
			if strings.Contains(out, "_secret") {
				t.Errorf("%s could read private files:\n%s", bin, out)
			}
			if !strings.Contains(out, "started") {
				t.Errorf("%s did not start: %s", bin, out)
			}
			if bin == ".local/bin/tool" && !strings.Contains(out, "needed") {
				t.Errorf("%s cannot reach its own library", bin)
			}
		}
	})
}

// Crimson's state holds the owner's key; no solver ever sees it.
func TestStateFolderIsHidden(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		prefix := t.TempDir()
		put(t, filepath.Join(prefix, "state", "owner.key"), "crk_secret", 0o600)
		put(t, filepath.Join(prefix, "bin", "tool"), "#!/bin/sh\ncat "+prefix+"/state/owner.key\necho started\n", 0o755)
		r.Hide = []string{filepath.Join(prefix, "state")}
		if _, out := run(t, r, Cmd{Path: filepath.Join(prefix, "bin", "tool"), Dir: t.TempDir()}, Limits{}); strings.Contains(out, "crk_") || !strings.Contains(out, "started") {
			t.Fatalf("output %q", out)
		}
	})
}

// A server that runs as root must not hand /etc's private files to solvers.
func TestPrivateSystemFilesAreHidden(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		if os.Getuid() != 0 {
			t.Skip("only root could read them")
		}
		if b, err := os.ReadFile("/etc/shadow"); err != nil || len(b) == 0 {
			t.Skip("no /etc/shadow here")
		}
		_, out := run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "cat /etc/shadow | wc -c; cat /etc/passwd | wc -c"}, Dir: t.TempDir()}, Limits{})
		f := strings.Fields(out)
		if len(f) < 2 || f[len(f)-2] != "0" || f[len(f)-1] == "0" {
			t.Fatalf("sizes of shadow and passwd inside: %q", out)
		}
	})
}

// Parts of a writable folder can stay read-only.
func TestProtectedPathsStayReadOnly(t *testing.T) {
	each(t, func(t *testing.T, r *Runner) {
		project := t.TempDir()
		put(t, filepath.Join(project, "runs", "a"), "keep", 0o644)
		run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "cd " + project + "; echo x > runs/a; echo y > new; mv runs gone"}, Dir: t.TempDir(), Writable: []string{project}, Protect: []string{filepath.Join(project, "runs")}}, Limits{})
		if b, _ := os.ReadFile(filepath.Join(project, "runs", "a")); string(b) != "keep" {
			t.Errorf("a protected file changed: %q", b)
		}
		if _, err := os.Stat(filepath.Join(project, "new")); err != nil {
			t.Error("the rest of the folder should be writable")
		}
	})
}

// What the monitor does for a program that may change only part of a folder
// must look like an ordinary folder with a read-only part.
func TestPartlyProtectedFolder(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	each(t, func(t *testing.T, r *Runner) {
		project, outside := t.TempDir(), t.TempDir()
		put(t, filepath.Join(project, ".git", "config"), "keep", 0o644)
		put(t, filepath.Join(project, "data", "a.txt"), "old", 0o644)
		put(t, filepath.Join(outside, "b.txt"), "keep", 0o644)
		script := `import os, sys, shutil, tempfile, threading
p, out = sys.argv[1:]
os.chdir(p)
os.umask(0o027)
def t(name, f):
    try: r = f(); print('did', name, '' if r is None else r)
    except OSError as e: print('no', name, e.errno)
def write(path, text, mode='w'):
    with open(path, mode) as f: f.write(text)
t('new', lambda: write('new.txt', 'one'))
t('append', lambda: write('new.txt', ' two', 'a'))
t('read', lambda: open('new.txt').read())
t('exclusive', lambda: write('new.txt', '', 'x'))
t('mode', lambda: oct(os.stat('new.txt').st_mode & 0o777))
t('chmod', lambda: os.chmod('new.txt', 0o700))
t('copy2', lambda: shutil.copy2('data/a.txt', 'data/b.txt'))
t('same time', lambda: abs(os.stat('data/a.txt').st_mtime - os.stat('data/b.txt').st_mtime) < 1e-6)
t('dirs', lambda: os.makedirs('x/y/z'))
t('rename', lambda: os.rename('new.txt', 'x/y/moved.txt'))
t('replace', lambda: os.replace('data/b.txt', 'data/a.txt'))
t('link', lambda: os.link('x/y/moved.txt', 'x/hard'))
t('symlink', lambda: os.symlink('y/moved.txt', 'x/soft'))
t('through link', lambda: write('x/soft', 'via'))
t('result', lambda: open('x/hard').read())
t('truncate', lambda: os.truncate('x/hard', 1))
t('unlink', lambda: os.unlink('x/soft'))
t('rmdir', lambda: os.rmdir('x/y/z'))
t('tree', lambda: shutil.copytree('x', 'copy'))
t('rmtree', lambda: shutil.rmtree('copy'))
t('temporary', lambda: tempfile.TemporaryFile(dir='.').write(b'x'))
t('dirfd', lambda: os.close(os.open('fd.txt', os.O_CREAT|os.O_WRONLY, dir_fd=os.open('data', os.O_RDONLY))))
t('from run', lambda: (write(os.environ['HOME']+'/h', 'h'), shutil.move(os.environ['HOME']+'/h', 'fromrun'))[1])
def many(k):
    for i in range(50): write('x/%d-%d' % (k, i), 'x')
ts = [threading.Thread(target=many, args=(k,)) for k in range(4)]
[x.start() for x in ts]; [x.join() for x in ts]
t('threads', lambda: len([n for n in os.listdir('x') if '-' in n]))
print('--')
t('config', lambda: write('.git/config', 'evil'))
t('hook', lambda: write('.git/hook', 'evil'))
t('odd path', lambda: write('data/../.git/./config', 'evil'))
t('soft', lambda: (os.symlink('.git', 'g'), write('g/config', 'evil')))
t('hard', lambda: (os.link('.git/config', 'h'), write('h', 'evil')))
t('git away', lambda: os.rename('.git', 'gone'))
t('config away', lambda: os.rename('.git/config', 'gone'))
t('swap', lambda: os.rename('data', '.git/data'))
t('rm', lambda: os.unlink('.git/config'))
t('trunc', lambda: os.truncate('.git/config', 0))
t('chmod git', lambda: os.chmod('.git/config', 0o777))
t('outside', lambda: write(out+'/b.txt', 'evil'))
t('outside soft', lambda: (os.symlink(out, 'o'), write('o/b.txt', 'evil')))
t('outside link', lambda: os.link(out+'/b.txt', 'taken'))
t('outside move', lambda: os.rename(out+'/b.txt', 'taken'))
t('project away', lambda: os.rename(p, p+'x'))
t('proc', lambda: write('/proc/self/cwd/../'+os.path.basename(p)+'/.git/config', 'evil'))
`
		dir := t.TempDir()
		put(t, filepath.Join(dir, "s.py"), script, 0o644)
		res, text := run(t, r, Cmd{Path: py, Args: []string{"s.py", project, outside}, Dir: dir, Writable: []string{project}, Protect: []string{filepath.Join(project, ".git")}}, Limits{})
		good, bad, ok := strings.Cut(text, "--\n")
		if !ok || res.ExitCode != 0 {
			t.Fatalf("%+v %s", res, text)
		}
		for _, line := range strings.Split(strings.TrimSpace(good), "\n") {
			if !strings.HasPrefix(line, "did ") && line != "no exclusive 17" {
				t.Errorf("should work: %s", line)
			}
		}
		for _, want := range []string{"did read one two", "did mode 0o640", "did same time True", "did result via", "did threads 200"} {
			if !strings.Contains(good, want) {
				t.Errorf("missing %q in\n%s", want, good)
			}
		}
		for _, line := range strings.Split(strings.TrimSpace(bad), "\n") {
			if !strings.HasPrefix(line, "no ") && !strings.HasPrefix(line, "did hard") {
				t.Errorf("should fail: %s", line)
			}
		}
		for path, want := range map[string]string{filepath.Join(project, ".git", "config"): "keep", filepath.Join(outside, "b.txt"): "keep"} {
			if b, _ := os.ReadFile(path); string(b) != want {
				t.Errorf("%s is now %q", path, b)
			}
		}
		if st, err := os.Stat(filepath.Join(project, ".git", "config")); err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("mode changed: %v %v", st, err)
		}
		if t.Failed() {
			t.Log(text)
		}
	})
}

// Git works in a repository whose settings and hooks are read-only, as in the
// terminal.
func TestGitWithProtectedHooks(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	each(t, func(t *testing.T, r *Runner) {
		project, home := t.TempDir(), t.TempDir()
		if out, err := exec.Command(git, "init", "-q", project).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		cmd, err := r.Interactive(Interactive{Path: "/bin/sh", Dir: project, Home: home, Writable: true,
			Protect: []string{filepath.Join(project, ".git", "config"), filepath.Join(project, ".git", "hooks")},
			Args: []string{"-c", `export GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@b GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@b
set -e
for i in 1 2 3; do echo $i > f$i; git add f$i; git commit -qm "c$i"; done
git checkout -q -b other; git mv f1 g1; git commit -qam moved; git gc -q; git stash list; git log --oneline | wc -l
set +e; git config user.name evil && echo CHANGED; echo x > .git/hooks/post-commit && echo CHANGED; mv .git/hooks .git/h2 && echo CHANGED; mv .git g && echo CHANGED
exit 0`}})
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		done, err := StartInteractive(cmd)
		if err != nil {
			t.Fatal(err)
		}
		if code := <-done; code != 0 && !strings.Contains(out.String(), "4\n") {
			t.Fatalf("exit %d: %s", code, out.String())
		}
		if strings.Contains(out.String(), "CHANGED") || !strings.Contains(out.String(), "4\n") {
			t.Fatal(out.String())
		}
		if b, err := exec.Command(git, "-C", project, "fsck", "--strict").CombinedOutput(); err != nil {
			t.Fatal(string(b))
		}
	})
}

// Python's worker processes need shared memory and a socket of their own.
func TestPythonWorkers(t *testing.T) {
	py, err := exec.LookPath("python3")
	if p := "/opt/crimson-modules/solvers/bin/python3"; err != nil || isFile(p) {
		py = p // new enough to use a fork server
	}
	if !isFile(py) {
		t.Skip("no python3")
	}
	each(t, func(t *testing.T, r *Runner) {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "w.py"), `import multiprocessing as mp, concurrent.futures as cf, sys
from multiprocessing import shared_memory
def f(x): return x * x
def g(name):
    m = shared_memory.SharedMemory(name); m.buf[0] = 7; m.close()
if __name__ == '__main__':
    for how in mp.get_all_start_methods():
        c = mp.get_context(how)
        with c.Pool(3) as p: assert sum(p.map(f, range(100))) == 328350
        m = shared_memory.SharedMemory(create=True, size=64)
        q = c.Process(target=g, args=(m.name,)); q.start(); q.join(); assert m.buf[0] == 7; m.close(); m.unlink()
        with cf.ProcessPoolExecutor(2, mp_context=c) as p: assert list(p.map(f, [3])) == [9]
        print('ok', how)
    with mp.Manager() as m: d = m.dict(a=1); assert d['a'] == 1
    print('done', mp.get_start_method())
`, 0o644)
		res, out := run(t, r, Cmd{Path: py, Args: []string{"w.py"}, Dir: dir}, Limits{})
		if res.ExitCode != 0 || !strings.Contains(out, "done") {
			t.Fatalf("%+v\n%s", res, out)
		}
		t.Log(strings.TrimSpace(out))
	})
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// The leak check of a sanitized program attaches to its own threads.
func TestTraceForSanitizers(t *testing.T) {
	cc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("no gcc")
	}
	each(t, func(t *testing.T, r *Runner) {
		dir := t.TempDir()
		put(t, filepath.Join(dir, "a.c"), "#include <stdlib.h>\nvolatile char *p;\nint main(int n, char **v) { p = malloc(10); if (n > 1) p = 0; else free((void *)p); return 0; }\n", 0o644)
		if res, out := run(t, r, Cmd{Path: cc, Args: []string{"-fsanitize=address", "-o", "a", "a.c"}, Dir: dir}, Limits{}); res.ExitCode != 0 {
			t.Skip(out)
		}
		program := filepath.Join(dir, "a")
		if res, out := run(t, r, Cmd{Path: program, Dir: dir, Trace: true}, Limits{}); res.ExitCode != 0 {
			t.Errorf("a clean program: %+v %s", res, out)
		}
		if _, out := run(t, r, Cmd{Path: program, Args: []string{"leak"}, Dir: dir, Trace: true}, Limits{}); !strings.Contains(out, "detected memory leaks") {
			t.Errorf("no leak reported: %s", out)
		}
	})
}
