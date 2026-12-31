package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/safepath"
)

func fileURI(p string) string { return (&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String() }

// confine checks a message from the editor: it must be a single JSON-RPC
// message, and every file it names must be inside the project. The workspace
// in initialize is always the project itself, whatever the editor says.
func confine(root string, body []byte) ([]byte, error) {
	var msg map[string]any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := d.Decode(&msg); err != nil || d.More() || msg == nil {
		return nil, actions.Errorf("bad_request", "send one JSON-RPC message")
	}
	if v, _ := msg["jsonrpc"].(string); v != "2.0" {
		return nil, actions.Errorf("bad_request", `a JSON-RPC message needs "jsonrpc":"2.0"`)
	}
	if msg["method"] == "initialize" {
		params, _ := msg["params"].(map[string]any)
		if params == nil {
			params = map[string]any{}
		}
		// The server lives in its own process namespace and would think that
		// an editor with some other process id has gone.
		params["processId"] = nil
		params["rootPath"] = root
		params["rootUri"] = fileURI(root)
		params["workspaceFolders"] = []any{map[string]any{"uri": fileURI(root), "name": filepath.Base(root)}}
		msg["params"] = params
	}
	if err := walk(root, msg, 0); err != nil {
		return nil, actions.Errorf("forbidden", "%v", err)
	}
	return json.Marshal(msg)
}

var errOutside = errors.New("only files in the project can be opened")

// walk looks for file URIs: in anything under a key that holds one, and in
// object keys (workspace edits map URIs to changes). Text such as a document's
// contents may mention any address.
func walk(root string, v any, depth int) error {
	if depth > 64 {
		return errors.New("the message is nested too deeply")
	}
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			if hasFileScheme(k) {
				if err := inside(root, k); err != nil {
					return err
				}
			}
			if s, ok := item.(string); ok {
				lower := strings.ToLower(k)
				switch {
				case strings.HasSuffix(lower, "uri"):
					if err := inside(root, s); err != nil {
						return err
					}
				case lower == "rootpath" && s != root:
					return errOutside
				}
				continue
			}
			if err := walk(root, item, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok && hasFileScheme(s) {
				if err := inside(root, s); err != nil {
					return err
				}
				continue
			}
			if err := walk(root, item, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasFileScheme(s string) bool { return len(s) >= 5 && strings.EqualFold(s[:5], "file:") }

func inside(root, uri string) error {
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Host != "" || u.Opaque != "" || !path.IsAbs(u.Path) {
		return errOutside
	}
	p := filepath.FromSlash(u.Path)
	if p == root || p == root+"/" {
		return nil
	}
	rel, ok := strings.CutPrefix(p, root+string(filepath.Separator))
	if !ok {
		return errOutside
	}
	if _, err := safepath.Clean(rel); err != nil {
		return errOutside
	}
	// A new file need not exist yet, but no link may lead out.
	if _, err := safepath.Resolve(root, rel, false); errors.Is(err, safepath.ErrOutside) {
		return errOutside
	}
	return nil
}
