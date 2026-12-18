package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type client struct {
	t   *testing.T
	srv *httptest.Server
	s   *Server
}

func newClient(t *testing.T) *client {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	web := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}
	s := New(web, fstest.MapFS{}, t.TempDir(), "test")
	ts := httptest.NewServer(s.Handler())
	s.addr = strings.TrimPrefix(ts.URL, "http://")
	t.Cleanup(ts.Close)
	return &client{t: t, srv: ts, s: s}
}

func (c *client) do(method, path string, body any, out any) int {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, rd)
	req.Header.Set("X-Crimson", "1")
	req.AddCookie(&http.Cookie{Name: "crimson_session", Value: c.s.Token})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (c *client) waitJob(id string) (string, []string) {
	for i := 0; i < 500; i++ {
		var j struct {
			Status string   `json:"status"`
			Runs   []string `json:"runs"`
		}
		c.do("GET", "/api/job?id="+id, nil, &j)
		if j.Status != "running" {
			return j.Status, j.Runs
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatal("job did not finish")
	return "", nil
}

const sceneJSON = `{"type":"mass-spring","title":"osc","duration":2,"dt":0.01,
 "masses":[{"name":"m","mass":1,"x0":0.1}],"springs":[{"a":"wall","b":"m","k":40,"c":0.5}],
 "sweep":{"param":"springs[0].c","start":0,"stop":2,"count":3}}`

func TestSceneRunSweepExportAndReopen(t *testing.T) {
	c := newClient(t)
	dir := filepath.Join(t.TempDir(), "proj")
	if code := c.do("POST", "/api/project/create", map[string]string{"path": dir, "name": "T"}, nil); code != 200 {
		t.Fatalf("create: %d", code)
	}
	if code := c.do("PUT", "/api/file", map[string]string{"path": "scenes/osc.scene.json", "text": sceneJSON}, nil); code != 200 {
		t.Fatalf("write: %d", code)
	}
	var job struct{ Job string }
	c.do("POST", "/api/run", map[string]any{"path": "scenes/osc.scene.json"}, &job)
	if st, ids := c.waitJob(job.Job); st != "done" || len(ids) != 1 {
		t.Fatalf("single run: %s %v", st, ids)
	}
	c.do("POST", "/api/run", map[string]any{"path": "scenes/osc.scene.json", "sweep": map[string]any{"param": "springs[0].c", "start": 0, "stop": 2, "count": 3}}, &job)
	st, ids := c.waitJob(job.Job)
	if st != "done" || len(ids) != 3 {
		t.Fatalf("sweep: %s %v", st, ids)
	}
	var exp struct {
		Path   string `json:"path"`
		Rows   int    `json:"rows"`
		Shared bool   `json:"shared_axis"`
	}
	series := []map[string]string{}
	for _, id := range ids {
		series = append(series, map[string]string{"run_id": id, "label": "m position"})
	}
	if code := c.do("POST", "/api/export/csv", map[string]any{"series": series, "name": "sweep"}, &exp); code != 200 {
		t.Fatalf("export: %d", code)
	}
	if !exp.Shared || exp.Rows != 201 || exp.Path != "exports/sweep.csv" {
		t.Fatalf("export: %+v", exp)
	}
	b, err := os.ReadFile(filepath.Join(dir, "exports", "sweep.csv"))
	if err != nil || !strings.HasPrefix(string(b), "time [s],") || strings.Count(strings.SplitN(string(b), "\n", 2)[0], ",") != 3 {
		t.Fatalf("csv: %q %v", string(b[:min(len(b), 200)]), err)
	}

	// Reopen in a fresh server: history and files are still there.
	c2 := newClient(t)
	if code := c2.do("POST", "/api/project/open", map[string]string{"path": dir}, nil); code != 200 {
		t.Fatalf("reopen: %d", code)
	}
	var list []map[string]any
	c2.do("GET", "/api/runs", nil, &list)
	if len(list) != 4 {
		t.Fatalf("runs after reopen: %d", len(list))
	}
}

func TestRunRejectsBadModelWithoutRecording(t *testing.T) {
	c := newClient(t)
	dir := filepath.Join(t.TempDir(), "proj")
	c.do("POST", "/api/project/create", map[string]string{"path": dir}, nil)
	c.do("PUT", "/api/file", map[string]string{"path": "scenes/bad.scene.json", "text": `{"duration":1,"dt":0.1,"masses":[]}`}, nil)
	var out map[string]any
	if code := c.do("POST", "/api/run", map[string]any{"path": "scenes/bad.scene.json"}, &out); code != 400 {
		t.Fatalf("expected 400, got %d %v", code, out)
	}
	var list []any
	c.do("GET", "/api/runs", nil, &list)
	if len(list) != 0 {
		t.Fatal("a rejected run should not be recorded")
	}
}

func TestMissingNgspiceIsReported(t *testing.T) {
	t.Setenv("NGSPICE_PATH", "/nonexistent/ngspice")
	c := newClient(t)
	dir := filepath.Join(t.TempDir(), "proj")
	c.do("POST", "/api/project/create", map[string]string{"path": dir}, nil)
	c.do("PUT", "/api/file", map[string]string{"path": "circuits/rc.crimson-circuit.json", "text": `{"components":[{"ref":"V1","kind":"V","n1":"in","n2":"0","value":5},{"ref":"R1","kind":"R","n1":"in","n2":"out","value":1000},{"ref":"C1","kind":"C","n1":"out","n2":"0","value":1e-6}],"duration":0.005,"timeStep":1e-5}`}, nil)
	var out struct {
		Error   string `json:"error"`
		Missing bool   `json:"missing"`
	}
	if code := c.do("POST", "/api/run", map[string]any{"path": "circuits/rc.crimson-circuit.json"}, &out); code != 400 || !out.Missing || !strings.Contains(out.Error, "ngspice") {
		t.Fatalf("got %d %+v", code, out)
	}
}

func TestGuard(t *testing.T) {
	c := newClient(t)
	res, _ := http.Get(c.srv.URL + "/api/state")
	if res.StatusCode != 401 {
		t.Errorf("no cookie: %d", res.StatusCode)
	}
	req, _ := http.NewRequest("PUT", c.srv.URL+"/api/file", strings.NewReader("{}"))
	req.AddCookie(&http.Cookie{Name: "crimson_session", Value: c.s.Token})
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != 403 {
		t.Errorf("no X-Crimson: %d", res.StatusCode)
	}
	req, _ = http.NewRequest("GET", c.srv.URL+"/api/state", nil)
	req.Host = "evil.example"
	req.AddCookie(&http.Cookie{Name: "crimson_session", Value: c.s.Token})
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != 403 {
		t.Errorf("bad host: %d", res.StatusCode)
	}
}
