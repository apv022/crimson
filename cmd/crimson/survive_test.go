package main

// A job belongs to the server, not to whoever asked for it. Real binary, real
// simulation: callers are killed, the server is killed, and the record must
// say what happened.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/tools"
)

// slowStart builds the binary and a project with a pendulum experiment.
func slowStart(t *testing.T) *node {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	if _, err := tools.NewRegistry().Python("mujoco", "numpy"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "crimson")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	n := &node{t: t, bin: bin, env: append(os.Environ(), "CRIMSON_HOME="+filepath.Join(dir, "state"), "CRIMSON_PROJECTS="+filepath.Join(dir, "projects"))}
	n.start()
	n.must("project_create", map[string]any{"name": "E"})
	n.must("write_file", map[string]any{"project": "E", "path": "models/wheel.urdf", "text": wheelURDF})
	n.must("write_file", map[string]any{"project": "E", "path": "experiments/w.json", "text": fmt.Sprintf(wheelExperiment, `{"type":"hold","commands":{"drive":0.1}}`)})
	return n
}

func (n *node) must(action string, args map[string]any) map[string]any {
	n.t.Helper()
	r, code := n.call(action, args)
	if code != 200 {
		n.t.Fatalf("%s: %v", action, r)
	}
	return r
}

// spin is a run of d simulated seconds; 1 s of computing does roughly 50 to
// 100 s of this experiment.
func spin(d string) map[string]any {
	return map[string]any{"project": "E", "operation": "robot.simulate", "params": map[string]any{"experiment": "experiments/w.json", "duration": d,
		"overrides": []any{map[string]any{"name": "simulation.record_rate", "value": "1 Hz"}}}}
}

func (n *node) samples(run string) int {
	r := n.must("telemetry", map[string]any{"project": "E", "run": run})
	list, _ := r["samples"].([]any)
	return len(list)
}

func TestJobsOutliveTheirCallers(t *testing.T) {
	n := slowStart(t)
	defer func() { n.stop(syscall.SIGTERM) }()

	// A command line that follows its run is killed without warning.
	args, _ := json.Marshal(spin("400 s")["params"])
	cli := exec.Command(n.bin, "do", "run", "--project", "E", "--operation", "robot.simulate", "--params", string(args), "--wait", "50")
	cli.Env = n.env
	if err := cli.Start(); err != nil {
		t.Fatal(err)
	}
	run := ""
	for i := 0; run == "" && i < 200; i++ {
		time.Sleep(50 * time.Millisecond)
		list, _ := n.must("runs", map[string]any{"project": "E"})["list"].([]any)
		if len(list) > 0 {
			run, _ = list[0].(map[string]any)["id"].(string)
		}
	}
	n.await(run, "running")
	_ = cli.Process.Kill()
	_ = cli.Wait()
	if s := n.status(run); s != "running" {
		t.Fatalf("the run was %s right after its caller died", s)
	}
	n.await(run, "succeeded")
	if r := n.must("get_run", map[string]any{"project": "E", "run": run}); r["metrics"] == nil {
		t.Error("no result:", r)
	}

	// The same for a page or a phone whose connection drops in a long poll.
	run = n.must("run", spin("400 s"))["id"].(string)
	n.await(run, "running")
	body := fmt.Sprintf(`{"project":"E","run":%q,"wait":50}`, run)
	poll := exec.Command("curl", "-s", "-m", "1", "-H", "Authorization: Bearer "+n.auth, "-H", "Content-Type: application/json", "-d", body, n.url+"api/v1/actions/get_run")
	if _, err := exec.LookPath("curl"); err == nil {
		if err := poll.Run(); err == nil {
			t.Log("the run ended within the poll")
		}
	}
	n.await(run, "succeeded")
}

func TestKilledServerLeavesAnHonestRecord(t *testing.T) {
	n := slowStart(t)
	sweep := spin("2 s")
	sweep["operation"], sweep["sweep"] = "robot.simulate", map[string]any{"param": "duration", "values": []any{"1 s", "40000 s"}}
	parent := n.must("run", sweep)["id"].(string)
	single := n.must("run", spin("40000 s"))["id"].(string)

	// Wait until the short point is done and the long ones report.
	long, short := "", ""
	for i := 0; (long == "" || n.samples(long) == 0 || n.status(short) != "succeeded") && i < 600; i++ {
		time.Sleep(50 * time.Millisecond)
		for _, x := range n.must("runs", map[string]any{"project": "E"})["list"].([]any) {
			r := x.(map[string]any)
			if p, ok := r["point"].(map[string]any); ok {
				if p["index"] == 1.0 {
					long = r["id"].(string)
				} else {
					short = r["id"].(string)
				}
			}
		}
	}
	before := n.samples(long)
	if before == 0 {
		t.Fatal("the long run reported nothing")
	}
	n.stop(syscall.SIGKILL)
	for i := 0; alive(long) && i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if alive(long) {
		t.Error("the solver outlived the killed server")
	}

	n.start()
	defer func() { n.stop(syscall.SIGTERM) }()
	for name, run := range map[string]string{"sweep": parent, "its long run": long, "single run": single} {
		r := n.must("get_run", map[string]any{"project": "E", "run": run})
		if r["status"] != "interrupted" || r["check"] != nil || r["metrics"] != nil {
			t.Errorf("%s: %v, check %v, metrics %v", name, r["status"], r["check"], r["metrics"])
		}
		if e, _ := r["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), "retry") {
			t.Errorf("%s does not say what to do: %v", name, r["error"])
		}
	}
	if s := n.status(short); s != "succeeded" {
		t.Errorf("the point that had finished is now %s", s)
	}
	if after := n.samples(long); after < before {
		t.Errorf("%d of %d samples are left", after, before)
	}
	// The live values of a broken run stay readable, and it can be repeated.
	if r, code := n.call("samples", map[string]any{"project": "E", "run": long, "channels": "axle"}); code != 200 || r["source"] != "live" || r["status"] != "interrupted" {
		t.Error("samples of an interrupted run:", r)
	}
	again := n.must("retry", map[string]any{"project": "E", "run": single})["id"].(string)
	n.await(again, "running")
	n.must("cancel", map[string]any{"project": "E", "run": again})
	n.await(again, "cancelled")
}
