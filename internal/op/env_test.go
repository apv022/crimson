package op

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

func TestEnvStaysInTheRun(t *testing.T) {
	work, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "r.result.json"), []byte(`{"warnings":["outside"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(work, ".crimson")); err != nil {
		t.Fatal(err)
	}
	e := &Env{Work: work, Tools: tools.NewRegistry(), Sandbox: sandbox.New(sandbox.ModeAuto)}
	py, err := e.Python()
	if err != nil {
		t.Skip(err)
	}
	if _, err := e.Script(t.Context(), py, "r", "print(1)", map[string]string{"lib.py": "x = 1"}, nil); err == nil {
		t.Error("a script ran from a linked folder")
	}
	var v any
	if e.ReadJSON(".crimson/r.result.json", &v) == nil || e.Remove(".crimson/r.result.json") == nil {
		t.Error("a link was followed")
	}
	if items, _ := os.ReadDir(outside); len(items) != 1 {
		t.Fatalf("files appeared outside the run: %v", items)
	}
	if _, err := e.Exec(t.Context(), py, sandbox.Cmd{Args: []string{"-c", "1"}, Dir: filepath.Join(work, ".crimson")}); err == nil {
		t.Error("a linked working folder was accepted")
	}
}

func TestScriptsHaveAMemoryLimit(t *testing.T) {
	e := &Env{Work: t.TempDir(), Tools: tools.NewRegistry(), Sandbox: sandbox.New(sandbox.ModeAuto)}
	py, err := e.Python()
	if err != nil {
		t.Skip(err)
	}
	r, err := e.Script(t.Context(), py, "m", "import json, resource, sys\njson.dump({'warnings': [str(resource.getrlimit(resource.RLIMIT_AS)[0])]}, open(sys.argv[2], 'w'))\n", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Warnings[0] == "-1" {
		t.Fatal("no memory limit")
	}
	if e.Limits.MemoryMB != 0 {
		t.Error("the limit must not leak into the next program")
	}
}

// A run that is stopped for its memory says so.
func TestMemoryLimitIsNamed(t *testing.T) {
	e := &Env{Work: t.TempDir(), Tools: tools.NewRegistry(), Sandbox: sandbox.New(sandbox.ModeAuto), Limits: sandbox.Limits{MaxMemoryMB: 300}}
	bin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip(err)
	}
	_, err = e.Exec(t.Context(), &tools.Tool{Name: "Python", Path: bin}, sandbox.Cmd{Args: []string{"-c", "import time\nb = bytearray(600 << 20)\ntime.sleep(20)"}})
	if err == nil || !strings.Contains(err.Error(), "of memory in") || !strings.Contains(err.Error(), "over the limit of 0.3 GB") {
		t.Fatal(err)
	}
}
