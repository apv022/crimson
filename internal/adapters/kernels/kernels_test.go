package kernels

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/adapters/optest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/kernel"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/workspace"
)

type cells struct {
	assign, use, fail, partial, figure, picture, forever, sleep, write, network, exit, swallow string
}

var code = map[string]cells{
	"python": {
		assign: "import numpy as np\nx = 20\nv = np.arange(6).reshape(2, 3)\nprint('ready')", use: "x + 1", fail: "y = 5\nraise ValueError('broken')", partial: "print('no newline', end='')",
		figure: "import matplotlib.pyplot as plt\nplt.plot([0, 1, 2], [0, 1, 4]); plt.title('Curve')", picture: "plt.imshow([[1, 2], [3, 4]]); plt.title('Grid');",
		forever: "print('spin', flush=True)\nwhile True: pass", sleep: "import time\ntime.sleep(60)", write: "open('data/out.txt', 'w').write('kept')",
		network: "import socket\ntry:\n    socket.create_connection(('1.1.1.1', 443), 3); print('ONLINE')\nexcept OSError as e: print('offline')\ntry:\n    open('/etc/crimson-test', 'w'); print('ESCAPED')\nexcept OSError: print('contained')",
		exit:    "import os; os._exit(3)", swallow: "import sys\nprint(repr(sys.stdin.read()))",
	},
	"octave": {
		assign: "x = 20;\nv = [0 1 2; 3 4 5];\ndisp ('ready')", use: "x + 1", fail: "y = 5;\nerror ('broken');", partial: "printf ('no newline')",
		figure: "plot ([0 1 2], [0 1 4]); title ('Curve');", picture: "surf (peaks (8)); title ('Grid');",
		forever: "disp ('spin'); while true, end", sleep: "pause (60)", write: "f = fopen ('data/out.txt', 'w'); fputs (f, 'kept'); fclose (f);",
		network: "[s, o] = system ('(exec 3<>/dev/tcp/1.1.1.1/443) 2>/dev/null && echo ONLINE || echo offline'); disp (o)\n[f, m] = fopen ('/etc/crimson-test', 'w'); if (f < 0), disp ('contained'), else, disp ('ESCAPED'), end",
		exit:    "exit (3)", swallow: "input ('?')",
	},
	"julia": {
		assign: "x = 20\nv = [0 1 2; 3 4 5]\nprintln(\"ready\")", use: "x + 1", fail: "y = 5\nerror(\"broken\")", partial: "print(\"no newline\")",
		figure:  "Crimson.plot(0:2, [0, 1, 4]; title=\"Curve\")",
		forever: "println(\"spin\"); flush(stdout); while true; sum(rand(10)); end", sleep: "sleep(60)", write: "write(\"data/out.txt\", \"kept\");",
		network: "using Sockets\ntry\n    connect(ip\"1.1.1.1\", 443); println(\"ONLINE\")\ncatch\n    println(\"offline\")\nend\ntry\n    write(\"/etc/crimson-test\", \"x\"); println(\"ESCAPED\")\ncatch\n    println(\"contained\")\nend",
		exit:    "exit(3)", swallow: "read(stdin, String)",
	},
}

func TestKernels(t *testing.T) {
	sb := sandbox.New(sandbox.ModeAuto)
	m := kernel.NewManager(optest.Tools(), sb)
	t.Cleanup(m.Close)
	for _, l := range kernel.Languages() {
		c := code[l.ID()]
		t.Run(l.ID(), func(t *testing.T) {
			if err := l.Available(optest.Tools()); err != nil {
				t.Skip(err)
			}
			p, err := project.Create(filepath.Join(t.TempDir(), "it's a project"), "K", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := p.WriteBytes("data/in.txt", []byte("x")); err != nil {
				t.Fatal(err)
			}
			run := func(code string) *kernel.Reply {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				defer cancel()
				r, err := m.Exec(ctx, p, l.ID(), code)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			if r := run(c.assign); r.Error != "" || r.Stdout != "ready\n" {
				t.Fatalf("%+v", r)
			}
			r := run(c.use)
			if r.Error != "" || !strings.Contains(r.Stdout, "21") {
				t.Fatalf("state was lost: %+v", r)
			}
			vars := map[string]kernel.Variable{}
			for _, v := range r.Variables {
				vars[v.Name] = v
			}
			if vars["x"].Summary != "20" || !strings.Contains(vars["v"].Shape, "2") || vars["v"].Type == "" {
				t.Errorf("variables %+v", r.Variables)
			}
			if r = run(c.fail); !strings.Contains(r.Error, "broken") || !strings.Contains(r.Error, "2") && l.ID() != "octave" {
				t.Errorf("error %q", r.Error)
			}
			if r = run(c.partial); r.Stdout != "no newline" {
				t.Errorf("stdout %q", r.Stdout)
			}
			r = run(c.figure)
			if len(r.Views) != 1 || r.Views[0].Type != op.ViewPlot || r.Views[0].Title != "Curve" || r.Views[0].Plot.Series[0].Y[2] != 4 {
				t.Errorf("figure %+v %s", r.Views, r.Stdout+r.Error)
			}
			if c.picture != "" {
				if r = run(c.picture); len(r.Views) != 1 || !strings.HasPrefix(r.Views[0].File, "data:image/png;base64,iVBOR") {
					t.Errorf("picture %.200v %s", r.Views, r.Stdout+r.Error)
				}
			}
			if r = run(c.swallow); strings.Contains(r.Stdout, "crimson") {
				t.Errorf("user code read the control channel: %q", r.Stdout)
			}
			run(c.write)
			if b, _ := p.ReadBytes("data/out.txt", 100); string(b) != "kept" {
				t.Errorf("the project is not writable: %q", b)
			}
			if how, _ := sb.Describe(); how == "bubblewrap" {
				if r = run(c.network); !strings.Contains(r.Stdout, "offline") || !strings.Contains(r.Stdout, "contained") {
					t.Errorf("isolation: %q %s", r.Stdout, r.Error)
				}
				if _, err := os.Stat("/etc/crimson-test"); err == nil {
					t.Error("wrote outside the project")
				}
			}
			for name, cell := range map[string]string{"loop": c.forever, "sleep": c.sleep} {
				start := time.Now()
				time.AfterFunc(1500*time.Millisecond, func() { _ = m.Interrupt(p, l.ID()) })
				if r = run(cell); !strings.Contains(r.Error, "interrupted") || time.Since(start) > 14*time.Second {
					t.Errorf("%s: %+v after %s", name, r, time.Since(start))
				}
				if r = run(c.use); !strings.Contains(r.Stdout, "21") {
					t.Errorf("%s: variables were lost by the interrupt: %+v", name, r)
				}
			}
			// The time limit of a cell acts like an interrupt.
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			r, err = m.Exec(ctx, p, l.ID(), c.sleep)
			cancel()
			if err != nil || !strings.Contains(r.Error, "time limit") {
				t.Errorf("time limit: %+v %v", r, err)
			}
			if r = run(c.exit); r.Error == "" {
				t.Errorf("exit: %+v", r)
			}
			if r = run(strings.ReplaceAll(c.assign, "20", "30")); r.Error != "" {
				t.Errorf("no new session after exit: %+v", r)
			}
			if err := m.Reset(p, l.ID()); err != nil {
				t.Fatal(err)
			}
			if r = run(c.use); r.Error == "" {
				t.Errorf("variables survived a reset: %+v", r)
			}
		})
	}
}

// The same through the action a person or agent uses.
func TestKernelRunAction(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	w.ProjectHome = filepath.Join(dir, "projects")
	core := actions.New(w, "test")
	t.Cleanup(func() { core.Close(context.Background()) })
	person := jobs.Actor{Kind: "person", ID: "owner", Via: "test"}
	do := func(actor jobs.Actor, name string, args map[string]any) (map[string]any, error) {
		b, _ := json.Marshal(args)
		out, err := core.Dispatch(context.Background(), actor, name, b)
		if err != nil {
			return nil, err
		}
		b, _ = json.Marshal(out)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m, nil
	}
	pr, err := do(person, "project_create", map[string]any{"name": "Kernels"})
	if err != nil {
		t.Fatal(err)
	}
	id := pr["id"]
	for lang, c := range code {
		l := map[string]any{"project": id, "language": lang, "code": c.assign}
		r, err := do(person, "kernel_run", l)
		if err != nil {
			t.Logf("%s: %v", lang, err)
			continue
		}
		if r["stdout"] != "ready\n" {
			t.Errorf("%s: %v", lang, r)
		}
		l["code"] = c.use
		if r, err = do(person, "kernel_run", l); err != nil || !strings.Contains(r["stdout"].(string), "21") {
			t.Errorf("%s: %v %v", lang, r, err)
		}
		if _, err = do(person, "kernel_reset", map[string]any{"project": id, "language": lang}); err != nil {
			t.Error(err)
		}
	}
	caps, err := do(person, "capabilities", map[string]any{})
	if err != nil || len(caps["kernels"].([]any)) != 3 {
		t.Errorf("capabilities %v %v", caps["kernels"], err)
	}
	// An agent needs the owner's approval to run code.
	r, err := do(jobs.Actor{Kind: "agent", ID: "raygent", Via: "test"}, "kernel_run", map[string]any{"project": id, "language": "python", "code": "print(1)"})
	if err == nil && r["stdout"] != nil {
		t.Errorf("an agent ran code without approval: %v", r)
	}
}
