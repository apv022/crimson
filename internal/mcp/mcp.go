// Package mcp is a small Model Context Protocol bridge over stdio. It offers
// Crimson's actions as tools to clients of both protocol eras: the
// initialize handshake (2025-11-25 and earlier) and the stateless requests
// of 2026-07-28.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
)

// Modern is the stateless revision; Legacy lists handshake revisions.
const Modern = "2026-07-28"

// Legacy revisions, newest first.
var Legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// Tool is one callable action.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Backend lists and runs tools.
type Backend interface {
	Tools(ctx context.Context) ([]Tool, error)
	// Call returns the result of a tool; an error is reported to the model
	// as a failed call it can correct.
	Call(ctx context.Context, name string, args json.RawMessage) (any, error)
}

// Error is a failed call with a code that says what kind of failure it was.
type Error struct{ Code, Msg string }

func (e *Error) Error() string { return e.Msg }

// ErrNoTool means the name is not a tool.
var ErrNoTool = errors.New("there is no such tool")

const (
	maxLine      = 16 << 20
	maxResult    = 200 << 10
	prefix       = "crimson_"
	metaVersion  = "io.modelcontextprotocol/protocolVersion"
	metaCapable  = "io.modelcontextprotocol/clientCapabilities"
	instructions = "Crimson is an engineering workbench. crimson_skills lists instructions per area; read the one that fits with crimson_skill. crimson_capabilities finds an operation by everyday words, crimson_capability gives its input schema, which is params of crimson_run. crimson_file_format gives the schema of an experiment file. Long runs return at once; poll crimson_get_run with wait, and read curves with crimson_samples. Actions that execute code or delete, and all that only the owner decides, return an approval id to poll with crimson_approval. crimson_agents shows what you may do."
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Name            string                     `json:"name"`
		Arguments       json.RawMessage            `json:"arguments"`
		Meta            map[string]json.RawMessage `json:"_meta"`
	} `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers requests from in on out until in ends. Calls run
// concurrently so a long wait does not block other requests.
func Serve(ctx context.Context, in io.Reader, out io.Writer, version string, b Backend) error {
	var mu sync.Mutex
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx)
	// Calls in flight when the input ends are answered before stopping.
	defer cancel()
	defer wg.Wait()
	write := func(r response) {
		r.JSONRPC = "2.0"
		line, err := json.Marshal(r)
		if err != nil {
			line, _ = json.Marshal(response{JSONRPC: "2.0", ID: r.ID, Error: &rpcError{Code: -32603, Message: "could not encode the result"}})
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = out.Write(append(line, '\n'))
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	sem := make(chan struct{}, 8)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			write(response{ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "not valid JSON"}})
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue // notifications get no answer
		}
		if req.Method == "tools/call" {
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer func() { <-sem; wg.Done() }()
				write(handle(ctx, req, version, b))
			}()
			continue
		}
		write(handle(ctx, req, version, b))
	}
	return sc.Err()
}

func handle(ctx context.Context, req request, version string, b Backend) response {
	res := response{ID: req.ID}
	fail := func(code int, msg string, data any) response {
		res.Error = &rpcError{Code: code, Message: msg, Data: data}
		return res
	}
	modern := false
	if v, ok := req.Params.Meta[metaVersion]; ok {
		var requested string
		_ = json.Unmarshal(v, &requested)
		if requested != Modern {
			return fail(-32022, "unsupported protocol version", map[string]any{"supported": []string{Modern}, "requested": requested})
		}
		if _, ok := req.Params.Meta[metaCapable]; !ok {
			return fail(-32602, "missing "+metaCapable, nil)
		}
		modern = true
	}
	done := func(m map[string]any) response {
		if modern {
			m["resultType"] = "complete"
		}
		res.Result = m
		return res
	}
	info := map[string]any{"name": "crimson", "version": version}
	switch req.Method {
	case "initialize":
		v := Legacy[0]
		if slices.Contains(Legacy, req.Params.ProtocolVersion) {
			v = req.Params.ProtocolVersion
		}
		return done(map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": info, "instructions": instructions})
	case "server/discover":
		if !modern {
			return fail(-32602, "missing "+metaVersion, nil)
		}
		return done(map[string]any{"supportedVersions": []string{Modern}, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": info,
			"instructions": instructions, "ttlMs": 3600000, "cacheScope": "private"})
	case "ping":
		return done(map[string]any{})
	case "tools/list":
		list, err := b.Tools(ctx)
		if err != nil {
			return fail(-32603, err.Error(), nil)
		}
		for i := range list {
			list[i].Name = prefix + list[i].Name
		}
		m := map[string]any{"tools": list}
		if modern {
			m["ttlMs"], m["cacheScope"] = 60000, "private"
		}
		return done(m)
	case "tools/call":
		name, ok := strings.CutPrefix(req.Params.Name, prefix)
		if !ok {
			return fail(-32602, "unknown tool "+req.Params.Name, nil)
		}
		out, err := b.Call(ctx, name, req.Params.Arguments)
		if errors.Is(err, ErrNoTool) {
			return fail(-32602, "unknown tool "+req.Params.Name, nil)
		}
		text, isError := "", false
		if err != nil {
			text, isError = err.Error(), true
			var coded *Error
			if errors.As(err, &coded) {
				b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": coded.Code, "message": coded.Msg}})
				text = string(b)
			}
		} else if raw, err := json.Marshal(out); err != nil {
			text, isError = "could not encode the result", true
		} else {
			text = string(raw)
			if len(text) > maxResult {
				text = text[:maxResult] + `… (cut: use max_points, offset or a narrower read)`
			}
		}
		return done(map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isError})
	}
	return fail(-32601, "unknown method "+req.Method, nil)
}
