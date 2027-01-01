package solapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/workspace"
	"github.com/apv022/sol/sdk/go/sol"
)

func TestManifestIsAccepted(t *testing.T) {
	b, err := ManifestJSON("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	m, err := sol.ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"crimson.run", "crimson.capabilities", "crimson.get_run", "crimson.write_file"} {
		if _, ok := m.Action(name); !ok {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"crimson.approve", "crimson.project_trust", "crimson.project_open"} {
		if _, ok := m.Action(name); ok {
			t.Errorf("%s must not be offered", name)
		}
	}
	if a, _ := m.Action("crimson.delete_file"); a.Approval != sol.ApprovalAgents || a.Effect != sol.EffectDestructive {
		t.Errorf("delete_file %+v", a)
	}
	// Sol's validator accepts a quantity given as a string.
	a, _ := m.Action("crimson.run")
	if err := a.Input.Validate(json.RawMessage(`{"project":"p","operation":"x","params":{"l":"2 m"},"timeout":"1 min"}`)); err != nil {
		t.Error(err)
	}
}

func TestActionCallers(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = filepath.Join(dir, "projects")
	core := actions.New(w, "test")
	defer core.Close(context.Background())
	srv := httptest.NewServer(Actions(core))
	defer srv.Close()
	call := func(name, body string, h map[string]string) (int, string) {
		r, _ := http.NewRequest("POST", srv.URL+"/_sol/actions/crimson."+name, strings.NewReader(body))
		for k, v := range h {
			r.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var v any
		_ = json.NewDecoder(res.Body).Decode(&v)
		b, _ := json.Marshal(v)
		return res.StatusCode, string(b)
	}
	self := map[string]string{"Sol-Person": "p", "Sol-Device": "d", "Sol-Self": "1"}
	agent := map[string]string{"Sol-Person": "p", "Sol-Device": "d", "Sol-Self": "1", "Sol-Agent": "a1"}
	if code, body := call("projects", "{}", map[string]string{"Sol-Person": "someone"}); code != 403 {
		t.Fatal("a contact must be refused", code, body)
	}
	code, body := call("project_create", `{"name":"S"}`, agent)
	if code != 200 || !strings.Contains(body, `"id"`) {
		t.Fatal(code, body)
	}
	if code, body = call("write_file", `{"project":"S","path":"a.txt","text":"x"}`, agent); code != 200 {
		t.Fatal(code, body)
	}
	// Unapproved destructive calls wait in Crimson's queue.
	if code, body = call("delete_file", `{"project":"S","path":"a.txt"}`, agent); code != 200 || !strings.Contains(body, `"pending"`) {
		t.Fatal(code, body)
	}
	// Once approved in Sol's inbox the daemon sends the request time.
	approved := map[string]string{"Sol-Person": "p", "Sol-Self": "1", "Sol-Agent": "a1", "Sol-Requested": "2026-01-01T00:00:00Z"}
	if code, body = call("delete_file", `{"project":"S","path":"a.txt"}`, approved); code != 200 || !strings.Contains(body, `"deleted"`) {
		t.Fatal(code, body)
	}
	// Sol cannot show what code a call would run, so Crimson asks itself.
	if code, body = call("kernel_run", `{"project":"S","language":"python","code":"1"}`, approved); code != 200 || !strings.Contains(body, `"pending"`) {
		t.Fatal(code, body)
	}
	dry := map[string]string{"Sol-Self": "1", "Sol-Dry-Run": "1"}
	if code, body = call("write_file", `{"project":"S","path":"b.txt","text":"x"}`, dry); code != 200 || !strings.Contains(body, "would") {
		t.Fatal(code, body)
	}
	if code, body = call("read_file", `{"project":"S","path":"b.txt"}`, self); code != 404 {
		t.Fatal("dry run wrote", code, body)
	}
}
