package actions

import (
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"unicode/utf8"

	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/schema"
)

func openFile(root, rel string) (*os.File, fs.FileInfo, error) { return safepath.OpenIn(root, rel) }

// partLimit is the most of a file that one answer holds, and agentPart what an
// agent gets without asking for more.
const (
	partLimit = 4 << 20
	agentPart = 32 << 10
)

// readPart reads a piece of a file of any size: {text or base64}, and {size,
// next} when there is more. A piece of text ends between characters.
func readPart(root, rel string, offset, limit int64) (map[string]any, error) {
	f, st, err := openFile(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size := st.Size()
	from := min(offset, size)
	to := min(from+min(limit, partLimit), size)
	// A few bytes more on both sides show whether a character is cut.
	lo := max(0, from-3)
	b := make([]byte, min(to+3, size)-lo)
	n, err := f.ReadAt(b, lo)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	b = b[:n]
	at := func(x int64) int { return int(min(max(x-lo, 0), int64(len(b)))) }
	i, j := at(from), at(to)
	for k := 0; k < 3 && i > 0 && i < len(b) && !utf8.RuneStart(b[i]); k++ {
		i--
	}
	for k := 0; k < 3 && j < len(b) && j > i && !utf8.RuneStart(b[j]); k++ {
		j--
	}
	out := map[string]any{}
	if piece := b[i:j]; isText(piece) {
		out["text"] = string(piece)
		to = lo + int64(j)
	} else {
		out["base64"] = base64.StdEncoding.EncodeToString(b[at(from):at(to)])
	}
	if to < size || from > 0 {
		out["size"], out["next"] = size, to
	}
	return out, nil
}

func isText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, x := range b {
		if x == 0 {
			return false
		}
	}
	return true
}

func init() {
	register(&Action{Name: "file_history", Quiet: true,
		Summary: "Earlier versions of project files that agents replaced or deleted, kept by Crimson outside the project.",
		Returns: "a list of {version, path, replaced, by, action, size}, newest first; read_file takes a version",
		Params:  schema.Obj(projectParam, schema.F("path", schema.Str("Only this file")), schema.F("limit", schema.Int("Limit").With(50).Range(1, 2000))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			list, err := c.Core.Workspace.Versions(p.ID, cleaned(str(c.Args, "path")))
			if err != nil {
				return nil, err
			}
			return list[:min(len(list), int(c.Args["limit"].(float64)))], nil
		}})

	register(&Action{Name: "file_restore", Effect: Write,
		Summary: "Put an earlier version of a file back. The present content is kept as a version too.",
		Returns: "{path, size, sha256}",
		Params:  schema.Obj(projectParam, schema.R("version", schema.Str("Version").Doc("From file_history"))),
		Run: func(c *Call) (any, error) {
			p, err := openArg(c)
			if err != nil {
				return nil, err
			}
			v, b, err := c.Core.Workspace.VersionContent(p.ID, str(c.Args, "version"))
			if err != nil {
				return nil, Errorf("not_found", "%v", err)
			}
			writing.Lock()
			defer writing.Unlock()
			if err := c.keepAlways(p, v.Path); err != nil {
				return nil, err
			}
			if err := p.WriteBytes(v.Path, b); err != nil {
				return nil, Errorf("bad_request", "%v", err)
			}
			c.wrote(p, v.Path)
			return map[string]any{"path": v.Path, "size": len(b), "sha256": v.SHA256}, nil
		}})
}

// cleaned is a path as the history names it; a bad one matches nothing.
func cleaned(path string) string {
	if c, err := safepath.Clean(path); err == nil && path != "" {
		return c
	}
	return path
}
