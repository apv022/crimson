package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"time"

	"github.com/apv022/crimson"
	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
)

// conn sends commands either to the running server, which keeps jobs going
// after this command ends, or to a core inside this process.
type conn interface {
	call(ctx context.Context, name string, args map[string]any) (json.RawMessage, error)
	agent() bool
	remote() bool
	close()
}

type local struct {
	core  *actions.Core
	actor jobs.Actor
}

// wantFull asks for complete records: this program reads them itself.
func wantFull(name string, args map[string]any) map[string]any {
	a, ok := actions.Get(name)
	if !ok || a.Params.Properties["full"] == nil {
		return args
	}
	out := map[string]any{"full": true}
	maps.Copy(out, args)
	return out
}

func (l *local) call(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if l.actor.Via == "cli" {
		args = wantFull(name, args)
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	out, err := l.core.Dispatch(ctx, l.actor, name, b)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func (l *local) agent() bool  { return !l.actor.IsPerson() }
func (l *local) remote() bool { return false }

func (l *local) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	l.core.Close(ctx)
}

type remote struct {
	info    serverInfo
	token   string
	isAgent bool
	via     string
}

// serverError keeps the server's error code.
type serverError struct{ code, msg string }

func (e *serverError) Error() string { return e.msg }

func (r *remote) call(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if r.via == "cli" {
		args = wantFull(name, args)
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.info.URL+"api/v1/actions/"+name, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Crimson-Via", r.via)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the server at %s did not answer: %w", r.info.URL, err)
	}
	defer res.Body.Close()
	var out struct {
		Result json.RawMessage
		Error  *struct{ Code, Message string }
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("bad answer from the server (%s)", res.Status)
	}
	if out.Error != nil {
		return nil, &serverError{out.Error.Code, out.Error.Message}
	}
	return out.Result, nil
}

func (r *remote) agent() bool  { return r.isAgent }
func (r *remote) remote() bool { return true }
func (r *remote) close()       {}

// connect picks the server or an in-process core. CRIMSON_TOKEN or
// CRIMSON_AGENT make the caller an agent.
func connect(ctx context.Context, via string) (conn, error) {
	token, agentName := os.Getenv("CRIMSON_TOKEN"), os.Getenv("CRIMSON_AGENT")
	if info, ok := running(ctx); ok {
		r := &remote{info: *info, token: info.Token, via: via}
		switch {
		case token != "":
			r.token, r.isAgent = token, true
		case agentName != "":
			return nil, errors.New("a server is running: give the agent its token in CRIMSON_TOKEN (crimson token add " + agentName + ")")
		}
		return r, nil
	}
	w, err := openWorkspace()
	if err != nil {
		return nil, err
	}
	actor := jobs.Actor{Kind: "person", ID: "owner", Via: via}
	switch {
	case token != "":
		name, ok := w.AgentFor(token)
		if !ok {
			return nil, errors.New("CRIMSON_TOKEN is not a known agent token")
		}
		actor = jobs.Actor{Kind: "agent", ID: name, Via: via}
	case agentName != "":
		actor = jobs.Actor{Kind: "agent", ID: agentName, Via: via}
	}
	return &local{core: actions.New(w, crimson.Version), actor: actor}, nil
}

// decode calls an action and unmarshals the result.
func decode(ctx context.Context, c conn, name string, args map[string]any, v any) error {
	raw, err := c.call(ctx, name, args)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// follow streams a run's output to stderr until it ends. Interrupting a
// follow of a server's job leaves the job running; in this process it
// cancels the job.
func follow(ctx context.Context, c conn, project, run string, quiet bool) (*jobs.Record, error) {
	offset := float64(0)
	for {
		var rec jobs.Record
		err := decode(ctx, c, "get_run", map[string]any{"project": project, "run": run, "wait": 0.5}, &rec)
		if err != nil {
			return nil, err
		}
		for {
			var log struct {
				Text string  `json:"text"`
				Next float64 `json:"next"`
			}
			if err := decode(ctx, c, "run_log", map[string]any{"project": project, "run": run, "offset": offset}, &log); err != nil || log.Text == "" {
				break
			}
			if !quiet {
				fmt.Fprint(os.Stderr, log.Text)
			}
			offset = log.Next
		}
		if jobs.Terminal(rec.Status) {
			return &rec, nil
		}
		if ctx.Err() != nil {
			if !c.remote() {
				cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, _ = c.call(cctx, "cancel", map[string]any{"project": project, "run": run})
			}
			return &rec, ctx.Err()
		}
		if c.remote() {
			time.Sleep(200 * time.Millisecond)
		}
	}
}
