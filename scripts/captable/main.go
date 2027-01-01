// Command captable writes the operation tables of docs/CAPABILITIES.md from
// the JSON that "crimson capabilities --json" prints:
//
//	crimson capabilities --json | go run ./scripts/captable docs/CAPABILITIES.md
//
// Only the text between the "<!-- ops:DOMAIN -->" and "<!-- /ops -->" markers
// changes. The test in this folder fails when a table is out of date.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Row is the part of a capability that the tables show.
type Row struct {
	ID      string   `json:"id"`
	Domain  string   `json:"domain"`
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Risk    string   `json:"risk"`
	Needs   []string `json:"needs"`
}

var block = regexp.MustCompile(`(?s)<!-- ops:([a-z]+) -->.*?<!-- /ops -->`)

func needs(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	out := make([]string, len(list))
	for i, n := range list {
		if mods, ok := strings.CutPrefix(n, "python:"); ok {
			n = "python with " + strings.ReplaceAll(mods, ",", ", ")
		}
		out[i] = n
	}
	return strings.Join(out, ", ")
}

func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "<", "&lt;").Replace(s)
}

func table(rows []Row, domain string) string {
	var b strings.Builder
	b.WriteString("| Operation | What it does | Risk | Tools |\n| --- | --- | --- | --- |\n")
	for _, r := range rows {
		if r.Domain != domain {
			continue
		}
		risk := r.Risk
		if risk == "" {
			risk = "safe"
		}
		fmt.Fprintf(&b, "| `%s` | %s. %s | %s | %s |\n", r.ID, cell(r.Title), cell(r.Summary), risk, needs(r.Needs))
	}
	return b.String()
}

// Render replaces the tables in doc. Every domain must have exactly one.
func Render(doc string, rows []Row) (string, error) {
	count := map[string]int{}
	for _, r := range rows {
		count[r.Domain] = 0
	}
	var bad error
	out := block.ReplaceAllStringFunc(doc, func(s string) string {
		d := block.FindStringSubmatch(s)[1]
		if _, ok := count[d]; !ok {
			bad = fmt.Errorf("there are no operations in the domain %q", d)
			return s
		}
		count[d]++
		return "<!-- ops:" + d + " -->\n" + table(rows, d) + "<!-- /ops -->"
	})
	for d, n := range count {
		if n != 1 {
			bad = fmt.Errorf("the domain %q needs one table, found %d", d, n)
		}
	}
	return out, bad
}

func run(path string) error {
	var rows []Row
	if err := json.NewDecoder(os.Stdin).Decode(&rows); err != nil {
		return err
	}
	doc, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := Render(string(doc), rows)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(out), 0o644)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: crimson capabilities --json | go run ./scripts/captable docs/CAPABILITIES.md")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "captable:", err)
		os.Exit(1)
	}
}
