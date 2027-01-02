package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/mcp"
	"github.com/apv022/crimson/internal/workspace"
)

// The bridge offers an agent what an agent may do, typed, and its failures
// have a code.
func TestBridge(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = t.TempDir()
	c := &local{core: actions.New(w, "test"), actor: helper}
	defer c.close()
	var out bytes.Buffer
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"crimson_save_settings","arguments":{}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"crimson_run","arguments":{"project":"P","sweep":{"values":[1]}}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"crimson_capability","arguments":{"operation":"robot.simulate"}}}
`
	if err := mcp.Serve(context.Background(), strings.NewReader(in), &out, "1", backend{c}); err != nil {
		t.Fatal(err)
	}
	got := map[float64]string{}
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		got[m["id"].(float64)] = l
	}
	for _, a := range actions.All() {
		if strings.Contains(got[1], `"crimson_`+a.Name+`"`) == a.PersonOnly {
			t.Errorf("%s: owner only %v, and the list says otherwise", a.Name, a.PersonOnly)
		}
	}
	for id, want := range map[float64]string{1: `Returns {run, status, check, error, summary}`, 2: `unknown tool`,
		3: `{\"error\":{\"code\":\"bad_request\",\"message\":\"run: sweep.param: is required`, 4: `\"overrides\":{\"default\"`} {
		if !strings.Contains(got[id], want) {
			t.Errorf("%v: no %q in %.600s", id, want, got[id])
		}
	}
	// A client reads the whole list into its context.
	if n := len(got[1]); n > 45_000 {
		t.Errorf("the list of tools has %d bytes", n)
	} else {
		t.Log("tools/list:", n, "bytes")
	}
}
