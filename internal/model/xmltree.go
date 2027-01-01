package model

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Bounds on what a model file may hold.
const (
	maxXMLBytes  = 32 << 20
	maxXMLDepth  = 200
	maxXMLNodes  = 400_000
	maxBodies    = 2_000
	maxMeshBytes = 64 << 20
)

// node is one XML element. Comments and whitespace are not kept.
type node struct {
	Name     string // without its namespace prefix
	Space    string
	Attrs    []attr
	Children []*node
	Text     string
	Line     int
	File     string // the file it came from
}

type attr struct{ Name, Value string }

// parseXML reads a document into a tree. Document types and entity
// declarations are refused, and depth and size are bounded. count is the
// number of elements read so far, over all files of one model.
func parseXML(file string, data []byte, count *int) (*node, error) {
	if len(data) > maxXMLBytes {
		return nil, fmt.Errorf("the file is larger than %d MB", maxXMLBytes>>20)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("this is a binary file, not XML")
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(label) {
		case "utf-8", "us-ascii", "ascii":
			return in, nil
		}
		return nil, fmt.Errorf("the encoding %q is not supported; save the file as UTF-8", label)
	}
	var root *node
	var stack []*node
	var text [maxXMLDepth]strings.Builder // of the open elements
	for {
		line, _ := d.InputPos()
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("not valid XML: %w", err)
		}
		switch t := t.(type) {
		case xml.Directive:
			if len(t) >= 7 && strings.EqualFold(string(t[:7]), "DOCTYPE") {
				return nil, fmt.Errorf("line %d: document types and entities are not accepted", line)
			}
		case xml.StartElement:
			if *count++; *count > maxXMLNodes {
				return nil, fmt.Errorf("more than %d elements", maxXMLNodes)
			}
			if len(stack) >= maxXMLDepth {
				return nil, fmt.Errorf("line %d: elements are nested more than %d deep", line, maxXMLDepth)
			}
			n := &node{Name: t.Name.Local, Space: t.Name.Space, Line: line, File: file}
			seen := map[string]bool{}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" && a.Name.Space == "" {
					continue
				}
				name := a.Name.Local
				if a.Name.Space != "" {
					name = a.Name.Space + ":" + name
				}
				if seen[name] {
					return nil, fmt.Errorf("line %d: <%s> has the attribute %q twice", line, n.Name, name)
				}
				seen[name] = true
				n.Attrs = append(n.Attrs, attr{name, a.Value})
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("line %d: a second root element", line)
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, n)
				text[len(stack)-1].WriteByte(' ')
			}
			text[len(stack)].Reset()
			stack = append(stack, n)
		case xml.EndElement:
			top := len(stack) - 1
			stack[top].Text = strings.TrimSpace(text[top].String())
			stack = stack[:top]
		case xml.CharData:
			if len(stack) > 0 { // a comment may split it, also inside a list of numbers
				text[len(stack)-1].Write(t)
			}
		}
	}
	if root == nil {
		return nil, errors.New("the file has no XML element")
	}
	return root, nil
}

func (n *node) at() (string, int) {
	if n == nil {
		return "", 0
	}
	return n.File, n.Line
}

func (n *node) get(name string) (string, bool) {
	if n == nil {
		return "", false
	}
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value, true
		}
	}
	return "", false
}

func (n *node) attr(name string) string { v, _ := n.get(name); return v }

func (n *node) set(name, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, attr{name, value})
}

func (n *node) del(names ...string) {
	out := n.Attrs[:0]
	for _, a := range n.Attrs {
		keep := true
		for _, x := range names {
			keep = keep && a.Name != x
		}
		if keep {
			out = append(out, a)
		}
	}
	n.Attrs = out
}

func (n *node) child(name string) *node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (n *node) all(name string) []*node {
	var out []*node
	if n != nil {
		for _, c := range n.Children {
			if c.Name == name {
				out = append(out, c)
			}
		}
	}
	return out
}

// walk visits n and everything below it.
func (n *node) walk(fn func(*node)) {
	fn(n)
	for _, c := range n.Children {
		c.walk(fn)
	}
}

// add appends a child with attributes given as name, value pairs.
func (n *node) add(name string, kv ...string) *node {
	c := &node{Name: name}
	for i := 0; i+1 < len(kv); i += 2 {
		c.Attrs = append(c.Attrs, attr{kv[i], kv[i+1]})
	}
	n.Children = append(n.Children, c)
	return c
}

// String writes the tree as indented XML.
func (n *node) String() string {
	var b strings.Builder
	n.write(&b, 0)
	return b.String()
}

func (n *node) write(b *strings.Builder, depth int) {
	pad := strings.Repeat("  ", depth)
	b.WriteString(pad + "<" + n.Name)
	for _, a := range n.Attrs {
		b.WriteString(" " + a.Name + `="`)
		_ = xml.EscapeText(b, []byte(a.Value))
		b.WriteString(`"`)
	}
	if len(n.Children) == 0 && n.Text == "" {
		b.WriteString("/>\n")
		return
	}
	b.WriteString(">")
	_ = xml.EscapeText(b, []byte(n.Text))
	if len(n.Children) > 0 {
		b.WriteString("\n")
		for _, c := range n.Children {
			c.write(b, depth+1)
		}
		b.WriteString(pad)
	}
	b.WriteString("</" + n.Name + ">\n")
}

// parseFloats reads numbers separated by spaces.
func parseFloats(s string) ([]float64, error) {
	f := strings.Fields(s)
	out := make([]float64, 0, len(f))
	for _, x := range f {
		v, err := strconv.ParseFloat(x, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%q is not a finite number", clip(x, 40))
		}
		out = append(out, v)
	}
	return out, nil
}

func num(v float64) string { return strconv.FormatFloat(v+0, 'g', -1, 64) }

func nums(v ...float64) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = num(x)
	}
	return strings.Join(s, " ")
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
