package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type fake struct{}

func (fake) Tools(context.Context) ([]Tool, error) {
	return []Tool{{Name: "projects", Description: "d", InputSchema: map[string]any{"type": "object"}}}, nil
}

func (fake) Call(_ context.Context, name string, args json.RawMessage) (any, error) {
	switch name {
	case "projects":
		return map[string]any{"ok": true}, nil
	case "run":
		return nil, errors.New("missing project")
	}
	return nil, ErrNoTool
}

func exchange(t *testing.T, lines ...string) map[string]map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, "1", fake{}); err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]any{}
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		b, _ := json.Marshal(m["id"])
		got[string(b)] = m
	}
	return got
}

func TestBothEras(t *testing.T) {
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	got := exchange(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"crimson_projects","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"crimson_run"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"crimson_nope"}}`,
		`{"jsonrpc":"2.0","id":"d","method":"server/discover","params":{`+meta+`}}`,
		`{"jsonrpc":"2.0","id":"v","method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2030-01-01"}}}`,
		`not json`,
	)
	if len(got) != 8 {
		t.Fatalf("answers: %v", got)
	}
	if v := got["1"]["result"].(map[string]any)["protocolVersion"]; v != "2025-06-18" {
		t.Error("version", v)
	}
	list := got["2"]["result"].(map[string]any)
	if list["resultType"] != nil || list["tools"].([]any)[0].(map[string]any)["name"] != "crimson_projects" {
		t.Error(list)
	}
	if got["3"]["result"].(map[string]any)["isError"] != false || got["4"]["result"].(map[string]any)["isError"] != true {
		t.Error(got["3"], got["4"])
	}
	if got["5"]["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Error(got["5"])
	}
	if d := got[`"d"`]["result"].(map[string]any); d["resultType"] != "complete" {
		t.Error(d)
	}
	if got[`"v"`]["error"].(map[string]any)["code"].(float64) != -32022 {
		t.Error(got[`"v"`])
	}
	if got["null"]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Error(got["null"])
	}
}
