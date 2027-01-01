package server

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/workspace"
)

func setup(t *testing.T) (*httptest.Server, *actions.Core, string, string) {
	t.Helper()
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = filepath.Join(dir, "projects")
	core := actions.New(w, "test")
	t.Cleanup(func() { core.Close(context.Background()) })
	agent, err := w.NewToken("helper")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(nil)
	auth := NewLocal(owner, Hosts(ts.Listener.Addr(), nil), w.AgentFor)
	ts.Config.Handler = New(Options{Core: core, Auth: auth, Web: fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>x</title>")}}})
	ts.Start()
	t.Cleanup(ts.Close)
	return ts, core, owner, agent
}

func req(t *testing.T, ts *httptest.Server, method, path, body string, h map[string]string) (*http.Response, string) {
	t.Helper()
	r, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range h {
		if k == "Host" {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestSignIn(t *testing.T) {
	ts, _, owner, agent := setup(t)
	bearer := func(s string) map[string]string { return map[string]string{"Authorization": "Bearer " + s} }
	post := "/api/v1/actions/projects"
	for name, c := range map[string]struct {
		headers map[string]string
		code    int
	}{
		"none":         {nil, 401},
		"wrong":        {bearer("crk_wrong"), 401},
		"owner":        {bearer(owner), 200},
		"agent":        {bearer(agent), 200},
		"rebound host": {map[string]string{"Authorization": "Bearer " + owner, "Host": "evil.example"}, 421},
		"cross origin": {map[string]string{"Authorization": "Bearer " + owner, "Origin": "http://evil.example"}, 403},
		"cross site":   {map[string]string{"Authorization": "Bearer " + owner, "Sec-Fetch-Site": "cross-site"}, 403},
		"form post":    {map[string]string{"Authorization": "Bearer " + owner, "Content-Type": "application/x-www-form-urlencoded"}, 400},
	} {
		res, body := req(t, ts, "POST", post, "{}", c.headers)
		if res.StatusCode != c.code {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	res, _ := req(t, ts, "GET", "/?token="+owner, "", nil)
	to := res.Header.Get("Location")
	session, ok := strings.CutPrefix(to, "./#session=")
	if res.StatusCode != 303 || !ok || session == owner || strings.Contains(to, owner) {
		t.Fatal(res.StatusCode, to)
	}
	// No cookie carries anything: a browser would give it to any local port.
	for _, c := range res.Cookies() {
		if c.Value != "" || c.MaxAge >= 0 {
			t.Fatal("sets a cookie: ", c)
		}
	}
	header := map[string]string{"Crimson-Session": session}
	res, body := req(t, ts, "GET", "/api/v1/session", "", header)
	if res.StatusCode != 200 || !strings.Contains(body, `"person"`) {
		t.Fatal(res.StatusCode, body)
	}
	for name, c := range map[string]struct {
		method, path string
		headers      map[string]string
		code         int
	}{
		"session in a read":         {"GET", "/api/v1/session?session=" + session, nil, 200},
		"session in a write":        {"POST", post + "?session=" + session, nil, 401},
		"session header write":      {"POST", post, header, 200},
		"owner secret as session":   {"GET", "/api/v1/session?session=" + owner, nil, 401},
		"session as a token":        {"POST", post, bearer(session), 401},
		"old cookie":                {"GET", "/api/v1/session", map[string]string{"Cookie": "crimson_session=" + owner}, 401},
		"session from another site": {"POST", post, map[string]string{"Crimson-Session": session, "Origin": "http://evil.example"}, 403},
	} {
		if res, body := req(t, ts, c.method, c.path, "{}", c.headers); res.StatusCode != c.code {
			t.Errorf("%s: %d %s", name, res.StatusCode, body)
		}
	}
	if res, _ := req(t, ts, "GET", "/?token=nope", "", nil); res.StatusCode != 401 {
		t.Fatal(res.StatusCode)
	}
	res, body = req(t, ts, "GET", "/", "", nil)
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'self'") || !strings.Contains(body, "doctype") {
		t.Fatal(res.StatusCode, body)
	}
	// Agents are told to wait; only the owner decides.
	do := func(who, name, args string) (int, string) {
		res, body := req(t, ts, "POST", "/api/v1/actions/"+name, args, bearer(who))
		return res.StatusCode, body
	}
	if code, body := do(owner, "project_create", `{"name":"P"}`); code != 200 {
		t.Fatal(code, body)
	}
	if code, body := do(agent, "write_file", `{"project":"P","path":"n.svg","text":"<svg xmlns=\"http://www.w3.org/2000/svg\"><script>alert(1)</script></svg>"}`); code != 200 {
		t.Fatal(code, body)
	}
	if code, body := do(agent, "delete_file", `{"project":"P","path":"n.svg"}`); code != 202 || !strings.Contains(body, "approval") {
		t.Fatal(code, body)
	}
	if code, body := do(agent, "approvals", `{}`); code != 200 {
		t.Fatal(code, body)
	}
	if code, _ := do(agent, "approve", `{"id":"ap-x"}`); code != 403 {
		t.Fatal("agent approved", code)
	}
	// Project files are data: no script may run from them.
	res, body = req(t, ts, "GET", "/api/v1/files/P/n.svg", "", bearer(owner))
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(res.StatusCode, res.Header)
	}
	for _, path := range []string{"/api/v1/files/P/..%2f..%2fstate%2fworkspace.json", "/api/v1/files/P/%2e%2e/%2e%2e/state/owner.key", "/api/v1/runs/P/x/../../crimson.json"} {
		res, body := req(t, ts, "GET", path, "", bearer(owner))
		if res.StatusCode == 200 || strings.Contains(body, "hash") {
			t.Errorf("%s: %d %s", path, res.StatusCode, body)
		}
	}
}

func TestEventsResume(t *testing.T) {
	ts, core, owner, _ := setup(t)
	person := jobs.Actor{Kind: "person", ID: "owner", Via: "test"}
	create := func(name string) {
		if _, err := core.Dispatch(context.Background(), person, "project_create", []byte(`{"name":"`+name+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	// next connects and returns the first event after the given id.
	next := func(last string, during func()) (id, data string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+owner)
		if last != "" {
			r.Header.Set("Last-Event-ID", last)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "retry:") && during != nil {
				during()
			}
			if v, ok := strings.CutPrefix(line, "id: "); ok {
				id = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				return id, v
			}
		}
		t.Fatal("no event", sc.Err())
		return "", ""
	}
	id, data := next("", func() { create("first") })
	if !strings.Contains(data, "first") {
		t.Fatal(data)
	}
	// Events published while disconnected are replayed.
	create("second")
	if _, data = next(id, nil); !strings.Contains(data, "second") {
		t.Fatal(data)
	}
	// An id from before this server started asks the client to reload.
	if _, data = next("5", nil); !strings.Contains(data, `"reset"`) {
		t.Fatal(data)
	}
}

// Behind a proxy with a path prefix the browser must resolve the address.
func TestSignInRedirectIsRelative(t *testing.T) {
	ts, _, owner, _ := setup(t)
	res, _ := req(t, ts, "GET", "/?token="+owner, "", nil)
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "./#session=") {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
}

// The interface's policy allows scripts from its own origin, so a project's
// files must never be usable as scripts or styles.
func TestProjectFilesAreNeverScript(t *testing.T) {
	ts, core, owner, _ := setup(t)
	auth := map[string]string{"Authorization": "Bearer " + owner}
	if _, err := core.Dispatch(context.Background(), jobs.Actor{Kind: "person"}, "project_create", []byte(`{"name":"P"}`)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.js", "a.mjs", "a.css", "a.json", "a.wasm", "a.xhtml", "a.xml", "a.html", "a.svg", "a.JS", "a.unknown"} {
		if _, err := core.Dispatch(context.Background(), jobs.Actor{Kind: "person"}, "write_file", []byte(`{"project":"P","path":"`+name+`","text":"alert(1)"}`)); err != nil {
			t.Fatal(err)
		}
		res, body := req(t, ts, "GET", "/api/v1/files/P/"+name, "", auth)
		ct := res.Header.Get("Content-Type")
		if res.StatusCode != 200 || body != "alert(1)" {
			t.Fatalf("%s: %d %q", name, res.StatusCode, body)
		}
		if strings.Contains(ct, "javascript") || strings.Contains(ct, "css") || strings.Contains(ct, "wasm") || strings.Contains(ct, "xml") && !strings.Contains(ct, "svg") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s is served as %q", name, ct)
		}
		if p := res.Header.Get("Content-Security-Policy"); !strings.Contains(p, "sandbox") || !strings.Contains(p, "default-src 'none'") {
			t.Errorf("%s has the policy %q", name, p)
		}
	}
}

// A phone must not download the interface again on every visit.
func TestInterfaceIsKeptAndCompressed(t *testing.T) {
	ts, _, _, _ := setup(t)
	res, _ := req(t, ts, "GET", "/", "", map[string]string{"Accept-Encoding": "gzip"})
	tag := res.Header.Get("ETag")
	if res.StatusCode != 200 || tag == "" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Fatal(res.StatusCode, res.Header)
	}
	res, body := req(t, ts, "GET", "/", "", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": tag})
	if res.StatusCode != http.StatusNotModified || body != "" {
		t.Fatal(res.StatusCode, len(body))
	}
	if res, _ := req(t, ts, "GET", "/nope.js", "", nil); res.StatusCode != 404 {
		t.Fatal(res.StatusCode)
	}
	if res, body := req(t, ts, "GET", "/../server.go", "", nil); res.StatusCode == 200 && strings.Contains(body, "package server") {
		t.Fatal("served a file outside the interface")
	}
}
