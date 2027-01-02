package terminal

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/webio/webtest"
	"github.com/apv022/crimson/internal/workspace"
)

func serve(t *testing.T, lim Limits) *webtest.Server {
	t.Helper()
	if _, err := sandbox.New("").Isolated(); err != nil {
		t.Skip(err)
	}
	return webtest.Start(t, "terminal", func(c *actions.Core) http.Handler { return New(c, false, lim) })
}

type term struct {
	s      *webtest.Server
	id     string
	events <-chan webtest.Event
	text   strings.Builder
	last   string
	exit   string
}

func open(s *webtest.Server) *term {
	id, _ := s.Post("/open", map[string]any{"project": "P", "cols": 100, "rows": 30})["id"].(string)
	x := &term{s: s, id: id}
	x.events, _ = s.Stream("/"+id+"/stream", "")
	return x
}

func (x *term) typ(line string) {
	x.s.T.Helper()
	x.s.Post("/"+x.id+"/input", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte(line))})
}

// until reads output until it matches re.
func (x *term) until(re string) string {
	x.s.T.Helper()
	want := regexp.MustCompile(re)
	limit := time.After(30 * time.Second)
	for !want.MatchString(x.text.String()) {
		select {
		case e, ok := <-x.events:
			if !ok || e.Name == "exit" {
				x.exit = e.Data
				if want.MatchString("exit " + e.Data) {
					return e.Data
				}
				x.s.T.Fatalf("ended (%s) before %q:\n%s", e.Data, re, x.text.String())
			}
			b, err := base64.StdEncoding.DecodeString(e.Data)
			if err != nil {
				x.s.T.Fatal(err)
			}
			x.text.Write(b)
			x.last = e.ID
		case <-limit:
			x.s.T.Fatalf("no %q in:\n%s", re, x.text.String())
		}
	}
	return want.FindString(x.text.String())
}

func TestShellIsIsolated(t *testing.T) {
	t.Setenv("CRIMSON_TEST_SECRET", "do-not-leak")
	s := serve(t, Limits{})
	s.Write("hello.txt", "from the project")
	if err := os.MkdirAll(filepath.Join(s.Project.Root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Project.Root, ".git", "config"), []byte("[core]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	x := open(s)
	n := 0
	run := func(cmd, want string) {
		t.Helper()
		n++
		x.typ(cmd + "; echo done-$((" + strconv.Itoa(n) + "))\n")
		x.until(`done-` + strconv.Itoa(n) + `\r`)
		x.until(want)
	}
	run("cat hello.txt", `from the project`)
	run("echo made > new.txt", ``)
	if s.Read("new.txt") != "made\n" {
		t.Fatal("the project is not writable")
	}
	run("tty -s && echo it is a t'ty'", "it is a tty")
	run("echo env[$CRIMSON_TEST_SECRET]", `env\[\]`)
	run("cat "+s.Core.Workspace.Dir+"/workspace.json && echo leak'ed'", `No such file|Permission denied`)
	run("echo x >> .git/config || echo git'safe'", `gitsafe`)
	how, _ := s.Core.Sandbox.Isolated()
	if how == "landlock" { // no network namespace: the names of the interfaces stay visible
		run("echo > /dev/tcp/127.0.0.1/9", `Operation not permitted`)
	} else {
		run("ls /sys/class/net 2>/dev/null; cat /proc/net/dev | tail -n +3 | cut -d: -f1 | tr -d ' ' | paste -sd, | sed 's/^/net=/'", `net=lo\r`)
	}
	run("cd && pwd", regexp.QuoteMeta(filepath.Join("homes", s.Project.ID)))
	if strings.Contains(x.text.String(), "do-not-leak") || strings.Contains(x.text.String(), "leaked") {
		t.Fatal(x.text.String())
	}
	// Job control: Ctrl-C ends a foreground program and leaves the shell.
	x.typ("sleep 100\n")
	time.Sleep(300 * time.Millisecond)
	x.typ("\x03")
	x.typ("echo back:$?\n")
	x.until(`back:130`)
	x.typ("exit 7\n")
	if got := x.until(`exit {"code":7}`); got != `{"code":7}` {
		t.Fatal(got)
	}
	// Nothing that was typed or printed is in Crimson's records.
	b, _ := os.ReadFile(filepath.Join(s.Core.Workspace.Dir, "activity.jsonl"))
	if !strings.Contains(string(b), "terminal_open") || strings.Contains(string(b), "hello") {
		t.Fatalf("%s", b)
	}
}

func TestResizeResumeAndClose(t *testing.T) {
	s := serve(t, Limits{})
	x := open(s)
	x.typ("stty size\n")
	x.until(`30 100`)
	s.Post("/"+x.id+"/resize", map[string]int{"cols": 132, "rows": 43})
	x.typ("stty size\n")
	x.until(`43 132`)
	if code, _ := s.As(s.Owner, "/"+x.id+"/resize", map[string]int{"cols": 100000, "rows": 1}); code != 400 {
		t.Fatal(code)
	}
	// A client that comes back continues where it stopped.
	resumed := &term{s: s, id: x.id}
	resumed.events, _ = s.Stream("/"+x.id+"/stream", x.last)
	x.typ("echo second-$((40+2))\n")
	resumed.until(`second-42`)
	if strings.Contains(resumed.text.String(), "43 132") {
		t.Fatal("old output was sent again")
	}
	s.Post("/"+x.id+"/close", map[string]any{})
	resumed.until(`exit {"code":`)
	if code, _ := s.As(s.Owner, "/"+x.id+"/input", map[string]string{"data": "eA=="}); code != 404 {
		t.Fatal(code)
	}
}

func TestLimits(t *testing.T) {
	s := serve(t, Limits{Sessions: 2, Buffer: 4096, Idle: 700 * time.Millisecond})
	a := open(s)
	b := open(s)
	if code, out := s.As(s.Owner, "/open", map[string]any{"project": "P"}); code != 409 {
		t.Fatal(code, out)
	}
	// Only the last output is kept for someone who joins late.
	a.typ("seq 1 20000; echo fin'ished'\n")
	a.until(`finished`)
	late := &term{s: s, id: a.id}
	late.events, _ = s.Stream("/"+a.id+"/stream", "")
	late.until(`finished`)
	if n := late.text.Len(); n > 4096+200 {
		t.Fatalf("%d bytes kept", n)
	}
	// A watched terminal stays, however quiet.
	time.Sleep(1200 * time.Millisecond)
	a.typ("echo still'here'\n")
	a.until(`stillhere`)
	b.typ("exit\n")
	b.until(`exit {"code":0}`)
}

func TestIdleTerminalEnds(t *testing.T) {
	s := serve(t, Limits{Idle: 400 * time.Millisecond})
	id, _ := s.Post("/open", map[string]any{"project": "P"})["id"].(string)
	time.Sleep(1500 * time.Millisecond)
	x := &term{s: s, id: id}
	x.events, _ = s.Stream("/"+id+"/stream", "")
	x.until(`exit {"code":137}`)
}

func TestWhoMayOpen(t *testing.T) {
	s := serve(t, Limits{})
	body := map[string]any{"project": "P"}
	if code, _ := s.As(s.Agent, "/open", body); code != 403 {
		t.Fatal("agent:", code)
	}
	if code, _ := s.As("", "/open", body); code != 401 {
		t.Fatal("nobody:", code)
	}
	if code, _ := s.As(s.Owner, "/open", map[string]any{"project": "nope"}); code != 404 {
		t.Fatal(code)
	}
	if code, _ := s.As(s.Owner, "/open", []byte("{")); code != 400 {
		t.Fatal(code)
	}
	// Through Sol, or from another address, the owner must have allowed it.
	try := func(svc *Service, from string) int {
		r := httptest.NewRequest("POST", "/none/close", strings.NewReader("{}"))
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, r)
		return w.Code
	}
	sol, local := New(s.Core, true, Limits{}), New(s.Core, false, Limits{})
	defer sol.Close()
	defer local.Close()
	offered := func(svc *Service, from string) bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = from
		return svc.Offered(r)
	}
	if a, b, c := try(sol, "127.0.0.1:5"), try(local, "192.0.2.7:5"), try(local, "127.0.0.1:5"); a != 403 || b != 403 || c != 404 || offered(sol, "127.0.0.1:5") || offered(local, "192.0.2.7:5") || !offered(local, "127.0.0.1:5") {
		t.Fatal(a, b, c)
	}
	if err := s.Core.Workspace.SetSettings(workspace.Settings{RemoteTerminal: true}); err != nil {
		t.Fatal(err)
	}
	if a, b := try(sol, "127.0.0.1:5"), try(local, "192.0.2.7:5"); a != 404 || b != 404 || !offered(sol, "127.0.0.1:5") || !offered(local, "192.0.2.7:5") {
		t.Fatal(a, b)
	}
}

func TestNeedsIsolation(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no bwrap to be found
	t.Setenv("CRIMSON_TEST_ISOLATION", "bubblewrap")
	r := sandbox.New("")
	if _, err := r.Interactive(sandbox.Interactive{Path: "/bin/sh", Dir: "/", Home: "/"}); err == nil {
		t.Fatal("ran without isolation")
	}
}

func TestRing(t *testing.T) {
	r := newRing(4)
	r.write([]byte("abcdefghijkl"))
	if d, next, _, _ := r.read(0, 100); string(d) != "ijkl" || next != 12 {
		t.Fatal(string(d), next)
	}
	r.write([]byte("mn"))
	if d, next, _, _ := r.read(11, 100); string(d) != "lmn" || next != 14 {
		t.Fatal(string(d), next)
	}
	if d, next, _, ended := r.read(14, 100); len(d) != 0 || next != 14 || ended {
		t.Fatal(string(d), next)
	}
}
