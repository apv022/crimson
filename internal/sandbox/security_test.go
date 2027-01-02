package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolated(t *testing.T) *Runner {
	t.Helper()
	r := New(ModeAuto)
	if d, _ := r.Describe(); d != "bubblewrap" {
		t.Skip("bubblewrap not usable here: " + d)
	}
	return r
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
	r := isolated(t)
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
}

// A working folder that turned into a link would be mounted writable.
func TestWorkingFolderMustNotBeALink(t *testing.T) {
	r := isolated(t)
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
}

// Tools installed in the user's home must not bring the home with them.
func TestHomeToolsDoNotRevealHome(t *testing.T) {
	r := isolated(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := filepath.Join(home, ".local", "state", "crimson")
	put(t, filepath.Join(state, "owner.key"), "crk_secret", 0o600)
	put(t, filepath.Join(home, ".ssh", "id"), "ssh_secret", 0o600)
	put(t, filepath.Join(home, ".local", "share", "keyrings", "k"), "ring_secret", 0o600)
	put(t, filepath.Join(home, ".cargo", "credentials.toml"), "cargo_secret", 0o600)
	put(t, filepath.Join(home, ".local", "lib", "tool", "data"), "needed", 0o644)
	script := "#!/bin/sh\nfind " + home + " -type f -exec cat {} +\necho started\n"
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
}

// Crimson's state holds the owner's key; no solver ever sees it.
func TestStateFolderIsHidden(t *testing.T) {
	r := isolated(t)
	prefix := t.TempDir()
	put(t, filepath.Join(prefix, "state", "owner.key"), "crk_secret", 0o600)
	put(t, filepath.Join(prefix, "bin", "tool"), "#!/bin/sh\ncat "+prefix+"/state/owner.key\necho started\n", 0o755)
	r.Hide = []string{filepath.Join(prefix, "state")}
	if _, out := run(t, r, Cmd{Path: filepath.Join(prefix, "bin", "tool"), Dir: t.TempDir()}, Limits{}); strings.Contains(out, "crk_") || !strings.Contains(out, "started") {
		t.Fatalf("output %q", out)
	}
}

// A server that runs as root must not hand /etc's private files to solvers.
func TestPrivateSystemFilesAreHidden(t *testing.T) {
	r := isolated(t)
	if os.Getuid() != 0 {
		t.Skip("only root could read them")
	}
	if b, err := os.ReadFile("/etc/shadow"); err != nil || len(b) == 0 {
		t.Skip("no /etc/shadow here")
	}
	_, out := run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "cat /etc/shadow 2>/dev/null | wc -c; cat /etc/passwd | wc -c"}, Dir: t.TempDir()}, Limits{})
	f := strings.Fields(out)
	if len(f) < 2 || f[len(f)-2] != "0" || f[len(f)-1] == "0" {
		t.Fatalf("sizes of shadow and passwd inside: %q", out)
	}
}

// Parts of a writable folder can stay read-only.
func TestProtectedPathsStayReadOnly(t *testing.T) {
	r := isolated(t)
	project := t.TempDir()
	put(t, filepath.Join(project, "runs", "a"), "keep", 0o644)
	run(t, r, Cmd{Path: "/bin/sh", Args: []string{"-c", "cd " + project + "; echo x > runs/a; echo y > new; mv runs gone"}, Dir: t.TempDir(), Writable: []string{project}, Protect: []string{filepath.Join(project, "runs")}}, Limits{})
	if b, _ := os.ReadFile(filepath.Join(project, "runs", "a")); string(b) != "keep" {
		t.Errorf("a protected file changed: %q", b)
	}
	if _, err := os.Stat(filepath.Join(project, "new")); err != nil {
		t.Error("the rest of the folder should be writable")
	}
}
