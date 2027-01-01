package electronics

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Bounds for KiCad files. Real boards of a few hundred parts are far below.
const (
	maxKiCadBytes = 48 << 20
	maxSexprNodes = 4_000_000
	maxSexprDepth = 200
)

// sexpr is a list or an atom of a KiCad file.
type sexpr struct {
	atom   string
	quoted bool
	list   bool
	kids   []*sexpr
	line   int
}

// parseSexpr reads one s-expression without recursion, within the bounds.
func parseSexpr(data []byte) (*sexpr, error) {
	if len(data) > maxKiCadBytes {
		return nil, fmt.Errorf("the file is larger than %d MB", maxKiCadBytes>>20)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("the file is not UTF-8 text")
	}
	s := string(data)
	var root *sexpr
	var stack []*sexpr
	line, count := 1, 0
	add := func(n *sexpr) error {
		if count++; count > maxSexprNodes {
			return errors.New("the file has too many elements")
		}
		if len(stack) == 0 {
			if root != nil || !n.list {
				return fmt.Errorf("line %d: unexpected text outside the main list", line)
			}
			root = n
			return nil
		}
		top := stack[len(stack)-1]
		top.kids = append(top.kids, n)
		return nil
	}
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '\n':
			line++
			i++
		case ' ', '\t', '\r':
			i++
		case '(':
			n := &sexpr{list: true, line: line}
			if err := add(n); err != nil {
				return nil, err
			}
			if len(stack) >= maxSexprDepth {
				return nil, fmt.Errorf("line %d: lists are nested too deeply", line)
			}
			stack = append(stack, n)
			i++
		case ')':
			if len(stack) == 0 {
				return nil, fmt.Errorf("line %d: unmatched closing parenthesis", line)
			}
			stack = stack[:len(stack)-1]
			i++
		case '"':
			start := line
			j := i + 1
			escaped := false
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					escaped = true
					j++
				}
				if j < len(s) && s[j] == '\n' {
					line++
				}
				j++
			}
			if j >= len(s) {
				return nil, fmt.Errorf("line %d: a quoted text never ends", start)
			}
			text := s[i+1 : j]
			if escaped {
				text = unescape(text)
			}
			if err := add(&sexpr{atom: text, quoted: true, line: start}); err != nil {
				return nil, err
			}
			i = j + 1
		default:
			j := i
			for j < len(s) && !strings.ContainsRune(" \t\r\n()\"", rune(s[j])) {
				j++
			}
			if err := add(&sexpr{atom: s[i:j], line: line}); err != nil {
				return nil, err
			}
			i = j
		}
	}
	if len(stack) > 0 {
		return nil, fmt.Errorf("the file ends inside a list opened on line %d", stack[len(stack)-1].line)
	}
	if root == nil {
		return nil, errors.New("the file is empty")
	}
	return root, nil
}

func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// name is the first atom of a list.
func (n *sexpr) name() string {
	if n == nil || !n.list || len(n.kids) == 0 || n.kids[0].list {
		return ""
	}
	return n.kids[0].atom
}

// get returns the first child list called name, or nil.
func (n *sexpr) get(name string) *sexpr {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name() == name {
			return k
		}
	}
	return nil
}

func (n *sexpr) all(name string) []*sexpr {
	var out []*sexpr
	if n != nil {
		for _, k := range n.kids {
			if k.name() == name {
				out = append(out, k)
			}
		}
	}
	return out
}

// str returns atom i of a list ("" when missing).
func (n *sexpr) str(i int) string {
	if n == nil || i >= len(n.kids) || n.kids[i].list {
		return ""
	}
	return n.kids[i].atom
}

func (n *sexpr) num(i int) float64 {
	f, err := strconv.ParseFloat(n.str(i), 64)
	if err != nil || f != f || f > 1e9 || f < -1e9 {
		return 0
	}
	return f
}

// flag reports a bare atom such as hide, or a (hide yes) child.
func (n *sexpr) flag(name string) bool {
	if n == nil {
		return false
	}
	for _, k := range n.kids {
		if !k.list && !k.quoted && k.atom == name {
			return true
		}
		if k.name() == name {
			return k.str(1) != "no"
		}
	}
	return false
}

// property finds (property "Name" "Value" ...).
func (n *sexpr) property(name string) string {
	for _, p := range n.all("property") {
		if p.str(1) == name {
			return p.str(2)
		}
	}
	return ""
}

type point struct{ x, y float64 }

func (n *sexpr) point() point { return point{n.num(1), n.num(2)} }

func openKiCad(data []byte, want string) (*sexpr, error) {
	root, err := parseSexpr(data)
	if err != nil {
		return nil, err
	}
	if root.name() != want {
		return nil, fmt.Errorf("this is a %q file, not %s", clip(root.name(), 40), want)
	}
	return root, nil
}
