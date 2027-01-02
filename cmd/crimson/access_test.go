package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The command line as an owner and an agent use it, without and with a server.
func TestAgentsFromTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "crimson")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	env := append(os.Environ(), "CRIMSON_HOME="+filepath.Join(dir, "state"), "HOME="+dir, "XDG_STATE_HOME=", "CRIMSON_TOKEN=", "CRIMSON_AGENT=")
	run := func(as []string, args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env, cmd.Dir = append(env, as...), dir
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		err := cmd.Run()
		code := cmd.ProcessState.ExitCode()
		if code < 0 {
			t.Fatal(err)
		}
		if code != 0 {
			return errs.String() + out.String(), code
		}
		return strings.TrimSpace(out.String()), 0
	}
	steps := func(server bool) {
		t.Helper()
		secret, code := run(nil, "token", "add", "helper")
		if code != 0 || !strings.HasPrefix(secret, "crm_") || strings.Contains(secret, "\n") {
			t.Fatal(secret, code)
		}
		agent := []string{"CRIMSON_TOKEN=" + secret}
		if out, _ := run(nil, "token", "list"); out != "helper" {
			t.Errorf("token list: %q", out)
		}
		if out, code := run(nil, "do", "agent_set", "--agent", "helper", "--level", "read"); code != 0 {
			t.Fatal(out)
		}
		if out, code := run(agent, "do", "write_file", "--project", "P", "--path", "a", "--text", "x"); code == 0 || !strings.Contains(out, "needs the level edit") {
			t.Error(server, code, out)
		}
		// An agent's wish for more, or for another token, is a request.
		for _, args := range [][]string{{"do", "agent_set", "--agent", "helper", "--reset"}, {"token", "add", "another"}, {"token", "revoke", "helper"}} {
			if out, code := run(agent, args...); code != exitPending || !strings.Contains(out, "waiting for the owner's approval: ap-") {
				t.Errorf("server %v, %v: %d %s", server, args, code, out)
			}
		}
		out, _ := run(nil, "do", "approvals")
		var list []struct{ ID, Action string }
		if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 3 {
			t.Fatal(err, out)
		}
		for _, a := range slices.Backward(list) { // oldest first: a revoked agent's requests are dropped
			out, code := run(nil, "do", "approve", "--id", a.ID)
			if code != 0 || a.Action == "agent_token" != strings.Contains(out, "crm_") {
				t.Errorf("approve %s: %d %s", a.Action, code, out)
			}
		}
		if out, _ := run(nil, "do", "approvals", "--status", "all"); strings.Contains(out, "crm_") {
			t.Error("a token stays in the list of requests")
		}
		if out, code := run(agent, "do", "projects"); code == 0 {
			t.Error("a revoked token works:", out)
		}
		if out, code := run([]string{"CRIMSON_TOKEN=crm_wrong"}, "do", "projects"); code == 0 {
			t.Error("a wrong token works:", out)
		}
	}
	if out, code := run(nil, "do", "project_create", "--name", "P"); code != 0 {
		t.Fatal(out)
	}
	steps(false)
	n := &node{t: t, bin: bin, env: env}
	n.start()
	defer n.stop(syscall.SIGTERM)
	_, _ = run(nil, "do", "agent_set", "--agent", "helper", "--reset")
	_, _ = run(nil, "token", "revoke", "another")
	steps(true)
}
