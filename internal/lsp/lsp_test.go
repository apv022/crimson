package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
	"github.com/apv022/crimson/internal/webio/webtest"
)

func serve(t *testing.T, lim Limits) *webtest.Server {
	t.Helper()
	if _, err := sandbox.New("").Isolated(); err != nil {
		t.Skip(err)
	}
	return webtest.Start(t, "lsp", func(c *actions.Core) http.Handler { return New(c, lim) })
}

func need(t *testing.T, language string) {
	t.Helper()
	if x, err := specs[language].find(tools.NewRegistry()); err != nil {
		t.Skip(err)
	} else {
		t.Logf("%s %s", x.Name, x.Version)
	}
}

// client is a small editor.
type client struct {
	s      *webtest.Server
	id     string
	root   string
	events <-chan webtest.Event
	stop   func()
	last   string
	n      int
}

func open(s *webtest.Server, language string, trust bool) *client {
	s.T.Helper()
	out := s.Post("/open", map[string]any{"project": "P", "language": language, "trust": trust})
	c := &client{s: s, id: out["id"].(string), root: out["root"].(string)}
	c.events, c.stop = s.Stream("/"+c.id+"/stream", "")
	c.request("initialize", map[string]any{"processId": 1, "rootUri": "file:///", "capabilities": map[string]any{}})
	c.notify("initialized", map[string]any{})
	return c
}

func (c *client) notify(method string, params any) {
	c.s.T.Helper()
	c.s.Post("/"+c.id+"/send", map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// next returns the next message that match accepts, answering the server's
// own requests as an editor would.
func (c *client) next(what string, match func(m map[string]any) bool) map[string]any {
	c.s.T.Helper()
	limit := time.After(90 * time.Second)
	for {
		select {
		case e, ok := <-c.events:
			if !ok || e.Name == "exit" {
				c.s.T.Fatalf("server ended (%s) before %s", e.Data, what)
			}
			c.last = e.ID
			var m map[string]any
			if err := json.Unmarshal([]byte(e.Data), &m); err != nil {
				c.s.T.Fatal(err, e.Data)
			}
			if m["method"] != nil && m["id"] != nil {
				var result any
				if m["method"] == "workspace/configuration" {
					items, _ := m["params"].(map[string]any)["items"].([]any)
					result = make([]any, len(items))
				}
				c.s.Post("/"+c.id+"/send", map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": result})
				continue
			}
			if match(m) {
				return m
			}
		case <-limit:
			c.s.T.Fatalf("no %s", what)
		}
	}
}

func (c *client) request(method string, params any) any {
	c.s.T.Helper()
	result, failure := c.try(method, params)
	if failure != nil {
		c.s.T.Fatalf("%s: %v", method, failure)
	}
	return result
}

func (c *client) try(method string, params any) (result, failure any) {
	c.s.T.Helper()
	c.n++
	id := float64(c.n)
	c.s.Post("/"+c.id+"/send", map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	m := c.next("answer to "+method, func(m map[string]any) bool { return m["id"] == id && m["method"] == nil })
	return m["result"], m["error"]
}

func (c *client) edit(rel, language string) (uri string) {
	c.s.T.Helper()
	uri = c.root + "/" + rel
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": language, "version": 1, "text": c.s.Read(rel)}})
	return uri
}

// diagnostic waits for a problem containing text and returns its line.
func (c *client) diagnostic(uri, text string) int {
	c.s.T.Helper()
	line := -1
	c.next("diagnostic "+text, func(m map[string]any) bool {
		p, _ := m["params"].(map[string]any)
		if m["method"] != "textDocument/publishDiagnostics" || p["uri"] != uri {
			return false
		}
		for _, d := range p["diagnostics"].([]any) {
			d := d.(map[string]any)
			if strings.Contains(d["message"].(string), text) {
				line = int(d["range"].(map[string]any)["start"].(map[string]any)["line"].(float64))
				return true
			}
		}
		return false
	})
	return line
}

func at(uri string, line, char int) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": map[string]any{"line": line, "character": char}}
}

func text(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestClangd(t *testing.T) {
	need(t, "c")
	s := serve(t, Limits{})
	s.Write("fw/gain.h", "/* Doubles x. */\nint gain(int x);\n")
	s.Write("fw/main.c", "#include \"gain.h\"\nint main(void) {\n  return gain(1) + missing;\n}\n")
	c := open(s, "c", false)
	uri := c.edit("fw/main.c", "c")
	if line := c.diagnostic(uri, "missing"); line != 2 {
		t.Fatal(line)
	}
	if got := text(c.request("textDocument/definition", at(uri, 2, 10))); !strings.Contains(got, "fw/gain.h") {
		t.Fatal(got)
	}
	if got := text(c.request("textDocument/hover", at(uri, 2, 10))); !strings.Contains(got, "Doubles x") {
		t.Fatal(got)
	}
	// Files outside the project are refused before the server sees them.
	secret := map[string]any{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": "file:///etc/passwd", "languageId": "c", "version": 1, "text": ""}}}
	if code, out := s.As(s.Owner, "/"+c.id+"/send", secret); code != 403 {
		t.Fatal(code, out)
	}
	// A client that reconnects gets only what it has not seen.
	last := c.last
	c.stop()
	c.events, c.stop = s.Stream("/"+c.id+"/stream", last)
	c.request("shutdown", nil)
	s.Post("/"+c.id+"/close", map[string]any{})
	if code, _ := s.As(s.Owner, "/"+c.id+"/send", secret); code != 404 {
		t.Fatal(code)
	}
	// The project was only read.
	if _, err := os.Stat(filepath.Join(s.Project.Root, ".cache")); err == nil {
		t.Fatal("wrote into the project")
	}
}

func TestPylsp(t *testing.T) {
	need(t, "python")
	s := serve(t, Limits{})
	s.Write("scripts/a.py", "import math\n\ndef area(r):\n    \"\"\"Circle area.\"\"\"\n    return math.pi * r ** 2\n\nprint(area(undefined_radius))\n")
	c := open(s, "python", false)
	uri := c.edit("scripts/a.py", "python")
	if _, err := tools.NewRegistry().Python("pylsp.python_lsp", "pyflakes"); err != nil {
		t.Log("no pyflakes, so no diagnostics to test")
	} else if line := c.diagnostic(uri, "undefined_radius"); line != 6 {
		t.Fatal(line)
	}
	if got := text(c.request("textDocument/hover", at(uri, 6, 7))); !strings.Contains(got, "Circle area") {
		t.Fatal(got)
	}
	if got := text(c.request("textDocument/completion", at(uri, 4, 16))); !strings.Contains(got, "pi") {
		t.Fatal(got)
	}
}

func TestGopls(t *testing.T) {
	need(t, "go")
	s := serve(t, Limits{})
	s.Write("tool/go.mod", "module example.com/tool\n\ngo 1.21\n")
	s.Write("tool/main.go", "package main\n\nimport \"fmt\"\n\n// twice doubles x.\nfunc twice(x int) int { return 2 * x }\n\nfunc main() {\n\tvar unused int\n\tfmt.Println(twice(21))\n}\n")
	c := open(s, "go", false)
	uri := c.edit("tool/main.go", "go")
	if line := c.diagnostic(uri, "declared and not used"); line != 8 {
		t.Fatal(line)
	}
	if got := text(c.request("textDocument/hover", at(uri, 9, 14))); !strings.Contains(got, "twice doubles x") {
		t.Fatal(got)
	}
}

func TestRustNeedsTrust(t *testing.T) {
	need(t, "rust")
	s := serve(t, Limits{})
	s.Write("lib/Cargo.toml", "[package]\nname = \"lib\"\nversion = \"0.1.0\"\nedition = \"2021\"\n")
	s.Write("lib/Cargo.lock", "version = 3\n\n[[package]]\nname = \"lib\"\nversion = \"0.1.0\"\n")
	s.Write("lib/src/lib.rs", "/// Doubles x.\npub fn twice(x: i32) -> i32 { 2 * x }\npub fn four() -> i32 { twice(2) }\n")
	if code, out := s.As(s.Owner, "/open", map[string]any{"project": "P", "language": "rust"}); code != 403 || !strings.Contains(text(out), "build scripts") {
		t.Fatal(code, out)
	}
	c := open(s, "rust", true)
	uri := c.edit("lib/src/lib.rs", "rust")
	for range 60 { // it answers with nothing or an error until the project is loaded
		if got, _ := c.try("textDocument/hover", at(uri, 2, 24)); strings.Contains(text(got), "Doubles x") {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("no hover text")
}

func TestOwnerOnlyAndLimits(t *testing.T) {
	need(t, "c")
	s := serve(t, Limits{Sessions: 1, Idle: 500 * time.Millisecond})
	body := map[string]any{"project": "P", "language": "c"}
	if code, _ := s.As(s.Agent, "/open", body); code != 403 {
		t.Fatal("agent:", code)
	}
	if code, _ := s.As("", "/open", body); code != 401 {
		t.Fatal("nobody:", code)
	}
	if code, _ := s.As(s.Owner, "/open", map[string]any{"project": "P", "language": "cobol"}); code != 400 {
		t.Fatal(code)
	}
	id := s.Post("/open", body)["id"].(string)
	if code, _ := s.As(s.Owner, "/open", body); code != 409 {
		t.Fatal(code)
	}
	time.Sleep(1500 * time.Millisecond) // nobody listens: it is stopped
	ev, _ := s.Stream("/"+id+"/stream", "")
	if e := <-ev; e.Name != "exit" {
		t.Fatal(e)
	}
}

func TestFraming(t *testing.T) {
	var b bytes.Buffer
	for _, m := range []string{`{"a":"é😀"}`, `{}`} {
		if err := writeMessage(&b, []byte(m)); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.HasPrefix(b.String(), "Content-Length: 14\r\n\r\n") { // bytes, not characters
		t.Fatalf("%q", b.String())
	}
	b.WriteString("content-type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length: 2\r\n\r\n[]")
	r := bufio.NewReader(&b)
	for _, want := range []string{`{"a":"é😀"}`, `{}`, `[]`} {
		got, err := readMessage(r)
		if err != nil || string(got) != want {
			t.Fatal(string(got), err)
		}
	}
	for _, bad := range []string{"\r\n", "Content-Length: -1\r\n\r\n", "Content-Length: 99999999999\r\n\r\n", "nonsense\r\n\r\n", "Content-Length: 5\r\n\r\nab", "X: " + strings.Repeat("a", 9000)} {
		if _, err := readMessage(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Errorf("accepted %.40q", bad)
		}
	}
	if got := oneLine([]byte("{\r\n \"a\": \"x\\n\"\n}")); string(got) != `{ "a": "x\n"}` {
		t.Fatalf("%q", got)
	}
}

func TestConfine(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a b.c"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	msg := func(params string) error {
		_, err := confine(root, []byte(`{"jsonrpc":"2.0","method":"x","params":`+params+`}`))
		return err
	}
	in := fileURI(root)
	for _, ok := range []string{
		`{"textDocument":{"uri":"` + in + `/a%20b.c","text":"see file:///etc/passwd"}}`,
		`{"textDocument":{"uri":"` + in + `/new/file.c"}}`,
		`{"edit":{"changes":{"` + in + `/a.c":[]}}}`,
		`null`,
	} {
		if err := msg(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		`{"textDocument":{"uri":"file:///etc/passwd"}}`,
		`{"textDocument":{"uri":"` + in + `/../x"}}`,
		`{"textDocument":{"uri":"` + in + `/%2e%2e/x"}}`,
		`{"textDocument":{"uri":"` + in + `x/a.c"}}`,
		`{"textDocument":{"uri":"` + in + `/out/passwd"}}`,
		`{"textDocument":{"uri":"file://host` + root + `/a.c"}}`,
		`{"textDocument":{"uri":"/etc/passwd"}}`,
		`{"textDocument":{"uri":"http://example.com/a.c"}}`,
		`{"files":[{"oldUri":"` + in + `/a.c","newUri":"file:///tmp/a.c"}]}`,
		`{"changes":{"FILE:///etc/passwd":[]}}`,
		`{"arguments":["file:///etc/passwd"]}`,
		`{"rootPath":"/etc"}`,
	} {
		if msg(bad) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, bad := range []string{`[]`, `{}`, `{"jsonrpc":"2.0"} {}`, `x`, `null`} {
		if _, err := confine(root, []byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	out, err := confine(root, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":"file:///","processId":9}}`))
	if err != nil || !strings.Contains(string(out), `"processId":null`) || !strings.Contains(string(out), `"rootUri":"`+in+`"`) {
		t.Fatal(string(out), err)
	}
}
