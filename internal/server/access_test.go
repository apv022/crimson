package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The downloads and the event stream are not actions, and hold to the owner's
// settings all the same.
func TestLimitedAgentOverHTTP(t *testing.T) {
	ts, core, owner, agent := setup(t)
	as := func(secret, name, body string) (int, map[string]any) {
		t.Helper()
		res, text := req(t, ts, "POST", "/api/v1/actions/"+name, body, map[string]string{"Authorization": "Bearer " + secret})
		var out struct {
			Result map[string]any
			Error  map[string]any
		}
		_ = json.Unmarshal([]byte(text), &out)
		if out.Error != nil {
			return res.StatusCode, out.Error
		}
		return res.StatusCode, out.Result
	}
	project := func(name string) string {
		t.Helper()
		_, p := as(owner, "project_create", `{"name":"`+name+`"}`)
		id, _ := p["id"].(string)
		if code, e := as(owner, "write_file", `{"project":"`+id+`","path":"a.txt","text":"in `+name+`"}`); code != 200 {
			t.Fatal(e)
		}
		return id
	}
	mine, secret := project("Mine"), project("Secret")
	if code, e := as(owner, "agent_set", `{"agent":"helper","projects":["Mine"]}`); code != 200 {
		t.Fatal(e)
	}
	// Three ways for an agent to loosen that itself.
	for name, body := range map[string]string{"agent_set": `{"agent":"helper","reset":true}`, "agent_token": `{"agent":"fresh"}`, "save_settings": `{"sandbox":"off"}`} {
		if code, r := as(agent, name, body); code != 202 || r["status"] != "pending" {
			t.Errorf("%s: %d %v", name, code, r)
		}
	}
	id := core.Workspace.Approvals("pending")[0].ID
	if code, _ := as(agent, "approve", `{"id":"`+id+`"}`); code != 403 {
		t.Error("an agent approved:", code)
	}
	if a := core.Workspace.Agent("agent", "helper"); !a.Limited {
		t.Error("the limit is gone")
	}

	get := func(path string) (int, string) {
		res, body := req(t, ts, "GET", path, "", map[string]string{"Authorization": "Bearer " + agent})
		return res.StatusCode, body
	}
	if code, body := get("/api/v1/files/" + mine + "/a.txt"); code != 200 || body != "in Mine" {
		t.Error(code, body)
	}
	for _, path := range []string{"files/" + secret + "/a.txt", "files/Secret/a.txt", "files/secret/a.txt", "runs/" + secret + "/x/run.json", "files/" + mine + "/../" + secret + "/a.txt"} {
		if code, body := get("/api/v1/" + path); code != 404 && code != 301 && code != 307 || strings.Contains(body, "in Secret") {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}

	// The stream.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/events", nil)
	r.Header.Set("Authorization", "Bearer "+agent)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	as(owner, "write_file", `{"project":"`+secret+`","path":"b.txt","text":"x"}`)
	as(owner, "agent_set", `{"agent":"somebody","level":"read"}`)
	as(owner, "write_file", `{"project":"`+mine+`","path":"last.txt","text":"x"}`)
	sc, seen := bufio.NewScanner(res.Body), ""
	for sc.Scan() && !strings.Contains(seen, "last.txt") {
		seen += sc.Text() + "\n"
	}
	if !strings.Contains(seen, "last.txt") || strings.Contains(seen, secret) || strings.Contains(seen, "b.txt") || strings.Contains(seen, "somebody") {
		t.Errorf("the stream: %s", seen)
	}
	// Revoked is revoked, also for what is open already.
	if code, _ := as(owner, "agent_revoke", `{"agent":"helper"}`); code != 200 {
		t.Error(code)
	}
	if code, _ := get("/api/v1/files/" + mine + "/a.txt"); code != 401 {
		t.Error("a revoked token reads files:", code)
	}
	as(owner, "write_file", `{"project":"`+mine+`","path":"after.txt","text":"x"}`)
	for sc.Scan() {
		if strings.Contains(sc.Text(), "after.txt") {
			t.Fatal("a revoked token still receives events")
		}
	}
	if ctx.Err() != nil {
		t.Error("the stream of a revoked token stays open")
	}
}
