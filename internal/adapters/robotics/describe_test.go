package robotics

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/model"
)

// Every built-in controller says what it takes, and its text and the list of
// fields that it accepts agree.
func TestControllersDescribeThemselves(t *testing.T) {
	all, err := model.ExperimentSchema("control")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all["oneOf"].([]map[string]any) {
		typ := c["properties"].(map[string]any)["type"].(map[string]any)["const"].(string)
		if typ == "python" {
			continue
		}
		text, _ := c["description"].(string)
		props := c["properties"].(map[string]any)
		if text == "" || typ != "none" && len(props) < 6 {
			t.Errorf("%s: no description or fields: %v", typ, props)
		}
		// The names at the top level of the object shown in the text. The last
		// braces of a line may close it, so nesting is counted.
		depth, at := 0, strings.Index(text, "{")
		if at < 0 {
			continue
		}
		var shown []string
		for i := at; i < len(text); i++ {
			switch text[i] {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			case '"':
				if m := regexp.MustCompile(`^"(\w+)":`).FindStringSubmatch(text[i:]); m != nil && depth == 1 {
					shown = append(shown, m[1])
				}
			}
			if depth == 0 {
				break
			}
		}
		if len(shown) < 5 {
			t.Errorf("%s: only %v in the text", typ, shown)
		}
		for _, f := range shown {
			if props[f] == nil {
				t.Errorf("%s: %q is in the text and the controller refuses it", typ, f)
			}
		}
		for f := range props {
			if !slices.Contains(shown, f) && !strings.Contains(text, fmt.Sprintf("%q", f)) && f != "rate" && f != "state" {
				t.Errorf("%s: %q is accepted and not described", typ, f)
			}
		}
	}
}
