package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackActions(t *testing.T) {
	t.Setenv("CRIMSON_PACKS", filepath.Join(t.TempDir(), "packs"))
	c := newCore(t)
	out := do(t, c, agent, "packs", nil)
	list := out["packs"].([]any)
	if len(list) == 0 {
		t.Fatal("this build knows no packs")
	}
	core := list[0].(map[string]any)
	if core["name"] != "core" || core["state"] != "missing" || core["installed_bytes"].(float64) < 1e8 {
		t.Errorf("%v", core)
	}
	if _, err := tryDo(c, agent, "packs", map[string]any{"name": "nothing"}); err == nil || !strings.Contains(err.Error(), "core") {
		t.Error(err)
	}
	if _, err := tryDo(c, agent, "pack_install", nil); err == nil || !strings.Contains(err.Error(), "from") {
		t.Error(err)
	}
	// An agent cannot pass off a file of its own as a pack.
	dir := t.TempDir()
	known, _ := c.Tools.Packs.Providing("octave")
	if err := os.WriteFile(filepath.Join(dir, known.File), []byte("not a pack"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tryDo(c, agent, "pack_install", map[string]any{"names": []any{"core"}, "from": dir}); err == nil {
		t.Error("a foreign file was installed")
	}
	if p := do(t, c, agent, "packs", map[string]any{"name": "core"})["packs"].([]any)[0].(map[string]any); p["problem"] == nil || p["progress"] != nil {
		t.Errorf("the failure is not shown: %v", p)
	}
	if out := do(t, c, agent, "pack_remove", map[string]any{"name": "core"}); out["status"] != "pending" {
		t.Errorf("an agent deletes packs without approval: %v", out)
	}
	if _, err := tryDo(c, person, "pack_verify", map[string]any{"name": "core"}); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Error(err)
	}
}
