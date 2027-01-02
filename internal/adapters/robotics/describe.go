package robotics

// What the built-in controllers take is written once, at the top of each one
// and in the list of fields it accepts. Agents read it from there.

import (
	"regexp"
	"strings"

	"github.com/apv022/crimson/internal/model"
)

var (
	docString  = regexp.MustCompile(`(?s)^"""(.*?)"""`)
	fieldNames = regexp.MustCompile(`(?s)(?:^|\n)(?:FIELDS = |\s+unknown = set\(cfg\) - )\{(.*?)\}`)
	quoted     = regexp.MustCompile(`"(\w+)"`)
	heading    = regexp.MustCompile(`\n\n[A-Z][a-z]+\n-+\n`) // theory follows
)

func describe(source string) model.ControlDoc {
	d := model.ControlDoc{Fields: []string{"type", "rate"}}
	if m := docString.FindStringSubmatch(source); m != nil {
		d.Text = m[1]
		if at := heading.FindStringIndex(d.Text); at != nil {
			d.Text = d.Text[:at[0]]
		}
		d.Text = strings.TrimSpace(d.Text)
	}
	if m := fieldNames.FindStringSubmatch(source); m != nil {
		d.Fields = nil
		for _, f := range quoted.FindAllStringSubmatch(m[1], -1) {
			d.Fields = append(d.Fields, f[1])
		}
	}
	return d
}

func init() {
	files, _ := runtime.ReadDir("controllers")
	for _, f := range files {
		name := strings.TrimSuffix(f.Name(), ".py")
		if name == "base" {
			continue
		}
		b, err := runtime.ReadFile("controllers/" + f.Name())
		if err == nil {
			model.DescribeControl(strings.ReplaceAll(name, "_", "-"), describe(string(b)))
		}
	}
}
