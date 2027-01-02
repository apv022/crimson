package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/solapp"
)

// docs/AGENT-ACCESS.md names every way to do something in Crimson, and what the
// page calls is an action that an agent finds too.
func TestAccessDoc(t *testing.T) {
	const doc = "../../docs/AGENT-ACCESS.md"
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	web, cli := map[string]bool{}, map[string]bool{}
	find := func(into map[string]bool, text, pattern string) {
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
			for _, name := range m[1:] {
				if name != "" {
					into[name] = true
				}
			}
		}
	}
	if err := filepath.WalkDir("../../web/js", func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".js") {
			find(web, read(path), `\baction\((?:\w+ \? )?["'](\w+)["'](?: : ["'](\w+)["'])?`)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	find(cli, read("commands.go")+read("main.go")+read("client.go"), `(?:call|decode)\((?:ctx, )?(?:c, )?"(\w+)"`)
	cli["agent_token"], cli["agent_revoke"], cli["licenses"] = true, true, true
	if len(web) < 30 || len(cli) < 10 {
		t.Fatalf("found too few calls: %d in the page, %d in the commands", len(web), len(cli))
	}

	offered := map[string]bool{}
	for _, a := range actions.Actions(true) {
		offered[a.Name] = true
	}
	for name := range web {
		if !offered[name] {
			t.Errorf("the page calls %q, which is no action", name)
		}
	}
	sol := map[string]bool{}
	for _, a := range solapp.Manifest("1").Actions {
		sol[strings.TrimPrefix(a.Name, solapp.ID+".")] = true
	}

	mark := func(b bool) string {
		if b {
			return "yes"
		}
		return ""
	}
	var rows strings.Builder
	rows.WriteString("| Action | What it does | Effect | Level | Asks | Web | CLI |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, a := range actions.Actions(true) {
		level, asks := a.Level, a.Asks
		if level == "" {
			level = "read"
		}
		switch {
		case a.PersonOnly:
			level, asks = "", "refused: "+a.Why
		case a.Asks == "always" && a.Effect != actions.Destructive || a.Name == "agent_revoke":
			level, asks = "any", "always, the owner's decision"
		case a.Name == "cancel":
			asks = "the owner's own run"
		case a.Name == "kernel_run":
			asks = "code"
		case a.Asks == "sometimes":
			asks = "code, hardware"
		}
		if sol[a.Name] == a.PersonOnly {
			t.Errorf("%s: in Sol %v, refused to agents %v", a.Name, sol[a.Name], a.PersonOnly)
		}
		fmt.Fprintf(&rows, "| `%s` | %s | %s | %s | %s | %s | %s |\n", a.Name, strings.ReplaceAll(a.Summary, "|", "\\|"), a.Effect, level, asks, mark(web[a.Name]), mark(cli[a.Name]))
	}
	text := read(doc)
	head, rest, ok := strings.Cut(text, "<!-- actions -->\n")
	_, tail, ok2 := strings.Cut(rest, "<!-- /actions -->")
	if !ok || !ok2 {
		t.Fatal("the marks around the table are gone")
	}
	if want := head + "<!-- actions -->\n" + rows.String() + "<!-- /actions -->" + tail; want != text {
		if os.Getenv("CRIMSON_UPDATE_DOCS") == "" {
			t.Error("the table in docs/AGENT-ACCESS.md is not the actions of this build; CRIMSON_UPDATE_DOCS=1 writes it again")
		} else if err := os.WriteFile(doc, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		text = want
	}

	routes := regexp.MustCompile(`HandleFunc\("((?:GET|POST) /api/v1/[^"]+)"`).FindAllStringSubmatch(read("../../internal/server/server.go"), -1)
	mounts := regexp.MustCompile(`Name: "(\w+)", Handler`).FindAllStringSubmatch(read("mounts.go"), -1)
	if len(routes) < 5 || len(mounts) < 2 {
		t.Fatal("found too few paths:", routes, mounts)
	}
	for _, m := range routes {
		if !strings.Contains(tail, "`"+m[1]+"`") {
			t.Errorf("%s is not in %s", m[1], doc)
		}
	}
	for _, m := range mounts {
		if !strings.Contains(tail, "`/api/v1/"+m[1]+"/`") {
			t.Errorf("/api/v1/%s/ is not in %s", m[1], doc)
		}
	}
	body := read("main.go")
	body = body[strings.Index(body, "	switch name {"):]
	body = body[:strings.Index(body, "unknown command")]
	cases := strings.Join(regexp.MustCompile(`(?m)^	case .*`).FindAllString(body, -1), "\n")
	commands := regexp.MustCompile(`"([a-z-]+)"`).FindAllStringSubmatch(cases, -1)
	if len(commands) < 20 {
		t.Fatal("found too few commands:", commands)
	}
	for _, m := range commands {
		if !strings.HasPrefix(m[1], "-") && m[1] != "licences" && !strings.Contains(tail, "`"+m[1]+"`") {
			t.Errorf("the command %s is not in %s", m[1], doc)
		}
	}
}
