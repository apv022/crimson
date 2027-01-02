package main

// End-to-end failure tests with the real binary: a server killed mid-job, a
// restart, cancellation, a missing solver and broken input.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type node struct {
	t    *testing.T
	bin  string
	env  []string
	cmd  *exec.Cmd
	url  string
	auth string
}

func (n *node) start() {
	n.t.Helper()
	n.cmd = exec.Command(n.bin, "serve", "--listen", "127.0.0.1:0", "--quiet")
	n.cmd.Env = n.env
	var out bytes.Buffer
	n.cmd.Stdout, n.cmd.Stderr = &out, &out
	if err := n.cmd.Start(); err != nil {
		n.t.Fatal(err)
	}
	state := ""
	for _, kv := range n.env {
		if v, ok := strings.CutPrefix(kv, "CRIMSON_HOME="); ok {
			state = v
		}
	}
	for range 400 {
		var info serverInfo
		if b, err := os.ReadFile(filepath.Join(state, "server.json")); err == nil && json.Unmarshal(b, &info) == nil && info.PID == n.cmd.Process.Pid {
			n.url, n.auth = info.URL, info.Token
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	n.t.Fatal("server did not start: " + out.String())
}

func (n *node) stop(sig syscall.Signal) {
	_ = n.cmd.Process.Signal(sig)
	done := make(chan struct{})
	go func() { _ = n.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = n.cmd.Process.Kill()
		n.t.Error("the server did not stop")
	}
}

func (n *node) call(action string, args map[string]any) (map[string]any, int) {
	n.t.Helper()
	b, _ := json.Marshal(args)
	req, err := http.NewRequest("POST", n.url+"api/v1/actions/"+action, bytes.NewReader(b))
	if err != nil {
		n.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+n.auth)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		n.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		n.t.Fatalf("%s: %s", action, body)
	}
	if e, ok := out["error"].(map[string]any); ok {
		return e, res.StatusCode
	}
	if m, ok := out["result"].(map[string]any); ok {
		return m, res.StatusCode
	}
	return map[string]any{"list": out["result"]}, res.StatusCode
}

func (n *node) status(run string) string {
	r, _ := n.call("get_run", map[string]any{"project": "E", "run": run})
	s, _ := r["status"].(string)
	return s
}

func (n *node) await(run string, want ...string) string {
	n.t.Helper()
	for range 600 {
		s := n.status(run)
		for _, w := range want {
			if s == w {
				return s
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	n.t.Fatalf("run %s stayed %s, want %v", run, n.status(run), want)
	return ""
}

// alive reports whether a process whose command line holds marker runs.
func alive(marker string) bool {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if b, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil && strings.Contains(string(b), marker) {
			return true
		}
	}
	return false
}

func TestServerFailures(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "crimson")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	env := append(os.Environ(), "CRIMSON_HOME="+filepath.Join(dir, "state"), "CRIMSON_PROJECTS="+filepath.Join(dir, "projects"))
	n := &node{t: t, bin: bin, env: env}
	n.start()

	if r, code := n.call("project_create", map[string]any{"name": "E"}); code != 200 {
		t.Fatal(r)
	}
	write := func(path, text string) {
		if r, code := n.call("write_file", map[string]any{"project": "E", "path": path, "text": text}); code != 200 {
			t.Fatal(r)
		}
	}
	write("sleep.py", "import time\nfor i in range(600):\n    print('tick', i, flush=True)\n    time.sleep(0.2)\n")
	submit := func() string {
		r, code := n.call("run", map[string]any{"project": "E", "operation": "script.python", "params": map[string]any{"file": "sleep.py"}})
		if code != 200 {
			t.Fatal(r)
		}
		return r["id"].(string)
	}

	// Cancel stops the solver and everything it started.
	run := submit()
	n.await(run, "running")
	time.Sleep(500 * time.Millisecond)
	if _, code := n.call("cancel", map[string]any{"project": "E", "run": run}); code != 200 {
		t.Fatal("cancel")
	}
	n.await(run, "cancelled")

	// A killed server leaves no solver behind; the run is marked interrupted
	// after the restart and can be retried.
	run = submit()
	n.await(run, "running")
	time.Sleep(time.Second)
	if !alive(run) {
		t.Fatal("expected the solver to be running")
	}
	n.stop(syscall.SIGKILL)
	for i := 0; alive(run) && i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if alive(run) {
		t.Error("the solver outlived the killed server")
	}
	n.start()
	n.await(run, "interrupted")
	if r, _ := n.call("run_log", map[string]any{"project": "E", "run": run}); !strings.Contains(r["text"].(string), "tick 1") {
		t.Error("the log written before the crash is gone", r)
	}
	again, code := n.call("retry", map[string]any{"project": "E", "run": run})
	if code != 200 {
		t.Fatal(again)
	}
	n.await(again["id"].(string), "running")

	// A clean stop ends running jobs and records it.
	n.stop(syscall.SIGTERM)
	n.start()
	if s := n.status(again["id"].(string)); s != "interrupted" && s != "cancelled" {
		t.Error("after a clean stop:", s)
	}

	// Broken input fails with a message; nothing crashes.
	write("bad.cir", "nonsense\nR1 a\n.end\n")
	ac := func(netlist string) map[string]any {
		return map[string]any{"project": "E", "operation": "circuit.ac", "params": map[string]any{"netlist": netlist, "start": 1, "stop": 1000}, "wait": 20}
	}
	r, code := n.call("run", ac("bad.cir"))
	if code != 200 || r["status"] != "failed" {
		t.Error("broken netlist:", code, r)
	} else if e, _ := r["error"].(map[string]any); e == nil || e["message"] == "" {
		t.Error("broken netlist gave no message:", r)
	}
	write("rc.cir", "RC\nV1 1 0 AC 1\nR1 1 2 1k\nC1 2 0 1u\n.end\n")
	write("studies/broken.json", "{not json")
	if r, code := n.call("studies", map[string]any{"project": "E"}); code != 200 {
		t.Error(code, r)
	}
	if _, code := n.call("write_file", map[string]any{"project": "E", "path": "../escape", "text": "x"}); code == 200 {
		t.Error("escaped the project")
	}
	n.stop(syscall.SIGTERM)

	// A missing solver is named, with how to get it.
	bare := &node{t: t, bin: bin, env: append(env, "PATH="+dir, "CRIMSON_MODULES="+dir, "NGSPICE_PATH="+filepath.Join(dir, "ngspice"))}
	bare.start()
	defer bare.stop(syscall.SIGTERM)
	r, code = bare.call("run", ac("rc.cir"))
	msg, _ := r["message"].(string)
	if e, ok := r["error"].(map[string]any); ok {
		msg, _ = e["message"].(string)
	}
	if !strings.Contains(strings.ToLower(msg), "ngspice") {
		t.Error("missing solver:", code, r)
	}
}
