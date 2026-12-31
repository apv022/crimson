package crimson

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"
)

// The page runs under "script-src 'self'; style-src 'self'" and possibly a
// path prefix, so inline code, HTML strings and absolute URLs are bugs.
func TestWebIsCSPCleanAndRelative(t *testing.T) {
	bad := []struct {
		ext string
		re  *regexp.Regexp
	}{
		{".html", regexp.MustCompile(`(?i)<style|\sstyle=|\son[a-z]+=|<script(?:\s[^>]*)?>[^<]|(?:src|href)="(?:/|https?:)`)},
		{".js", regexp.MustCompile(`\.(?:inner|outer)HTML\s*=|insertAdjacentHTML|document\.write|\beval\(|new Function\(|cssText\s*=|setAttribute\("style"|(?:from|import\()\s*"/|fetch\("/`)},
		{".css", regexp.MustCompile(`url\(["']?(?:/|https?:)|@import`)},
	}
	web := Web()
	names := map[string]bool{}
	_ = fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		names[p] = true
		if d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(web, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range bad {
			if strings.HasSuffix(p, r.ext) {
				if m := r.re.Find(b); m != nil {
					t.Errorf("%s contains %q", p, m)
				}
			}
		}
		return nil
	})
	// Every module, icon and stylesheet that is named exists.
	imports := regexp.MustCompile(`(?:from|import|import\()\s*"(\.[^"]+)"`)
	icons := regexp.MustCompile(`\bicon(?:Button)?\("([a-z-]+)"|\bicon: "([a-z-]+)"`)
	symbols := ""
	for _, p := range []string{"icons.svg", "vendor/uikit/sprite.svg"} {
		b, _ := fs.ReadFile(web, p)
		symbols += string(b)
	}
	for p := range names {
		if !strings.HasSuffix(p, ".js") {
			continue
		}
		b, _ := fs.ReadFile(web, p)
		for _, m := range imports.FindAllStringSubmatch(string(b), -1) {
			if to := path.Join(path.Dir(p), m[1]); !names[to] {
				t.Errorf("%s imports %s, which does not exist", p, to)
			}
		}
		for _, m := range icons.FindAllStringSubmatch(string(b), -1) {
			if n := m[1] + m[2]; !strings.Contains(symbols, `id="`+n+`"`) {
				t.Errorf("%s uses the icon %q, which does not exist", p, n)
			}
		}
	}
}
