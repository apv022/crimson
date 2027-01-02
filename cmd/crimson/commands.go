package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/apv022/crimson"
	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/mcp"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/schema"
)

// value converts a command-line word to what a parameter expects. A leading
// @ reads a file; "@@" is a literal @.
func value(s *schema.Schema, word string) (any, error) {
	if rest, ok := strings.CutPrefix(word, "@"); ok {
		if strings.HasPrefix(rest, "@") {
			word = rest
		} else {
			var b []byte
			var err error
			if rest == "-" {
				b, err = io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
			} else {
				b, err = os.ReadFile(rest)
			}
			if err != nil {
				return nil, err
			}
			word = string(b)
		}
	}
	kind := ""
	if s != nil {
		kind = s.Type
	}
	trimmed := strings.TrimSpace(word)
	switch kind {
	case schema.String:
		return word, nil
	case schema.Boolean:
		b, err := strconv.ParseBool(trimmed)
		return b, err
	case schema.Number, schema.Integer:
		f, err := strconv.ParseFloat(trimmed, 64)
		return f, err
	case schema.Quantity:
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return f, nil
		}
		return word, nil
	}
	// Objects, arrays and parameters of unknown type are JSON when they look
	// like it.
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err == nil {
		return v, nil
	}
	if kind == schema.Array && s.Items != nil && s.Items.Type == schema.String {
		list := []any{}
		for _, w := range strings.Split(trimmed, ",") {
			if w = strings.TrimSpace(w); w != "" {
				list = append(list, w)
			}
		}
		return list, nil
	}
	if kind == schema.Object || kind == schema.Array {
		return nil, fmt.Errorf("expected JSON, got %q (@file reads it from a file, @- from standard input)", word)
	}
	return word, nil
}

// parseArgs turns --name value flags and key=value parameters into an
// action's JSON arguments.
func parseArgs(a *actions.Action, words []string) (map[string]any, error) {
	args := map[string]any{}
	params := map[string]any{}
	var opSpec *op.Spec
	for i := 0; i < len(words); i++ {
		w := words[i]
		if name, ok := strings.CutPrefix(w, "--"); ok {
			name, val, has := strings.Cut(name, "=")
			name = strings.ReplaceAll(name, "-", "_")
			if name == "json" {
				if !has {
					if i++; i == len(words) {
						return nil, errors.New("--json needs a value")
					}
					val = words[i]
				}
				v, err := value(&schema.Schema{Type: schema.Object}, val)
				if err != nil {
					return nil, err
				}
				m, ok := v.(map[string]any)
				if !ok {
					return nil, errors.New("--json needs an object")
				}
				for k, x := range m {
					args[k] = x
				}
				continue
			}
			prop := a.Params.Properties[name]
			if prop == nil {
				return nil, fmt.Errorf("%s has no --%s (crimson actions %s)", a.Name, name, a.Name)
			}
			if !has {
				if prop.Type == schema.Boolean && (i+1 == len(words) || strings.HasPrefix(words[i+1], "--")) {
					args[name] = true
					continue
				}
				if i++; i == len(words) {
					return nil, fmt.Errorf("--%s needs a value", name)
				}
				val = words[i]
			}
			v, err := value(prop, val)
			if err != nil {
				return nil, fmt.Errorf("--%s: %w", name, err)
			}
			if prop.Type == schema.Array {
				if list, ok := v.([]any); ok {
					args[name] = list
					continue
				}
			}
			args[name] = v
			continue
		}
		k, val, ok := strings.Cut(w, "=")
		if !ok || a.Params.Properties["params"] == nil {
			return nil, fmt.Errorf("unexpected %q", w)
		}
		if opSpec == nil {
			if id, _ := args["operation"].(string); id != "" {
				if o, ok := op.Get(id); ok {
					s := o.Spec()
					opSpec = &s
				}
			}
		}
		var prop *schema.Schema
		if opSpec != nil {
			prop = opSpec.Params.Properties[k]
		}
		v, err := value(prop, val)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		params[k] = v
	}
	if len(params) > 0 {
		if m, ok := args["params"].(map[string]any); ok {
			for k, v := range params {
				m[k] = v
			}
		} else {
			args["params"] = params
		}
	}
	return args, nil
}

// codeOf is the kind of a failure, as the server or the core in this process
// gave it.
func codeOf(err error) string {
	var se *serverError
	if errors.As(err, &se) {
		return se.code
	}
	return actions.Code(err)
}

func report(err error) error {
	code := codeOf(err)
	_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
	return &exitErr{exitError, ""}
}

func cmdDo(ctx context.Context, words []string) error {
	if len(words) == 0 {
		return usageError("crimson do ACTION [--name value ...]; see crimson actions")
	}
	name := words[0]
	a, ok := actions.Get(name)
	if !ok {
		return usageError("there is no action %q (crimson actions)", name)
	}
	args, err := parseArgs(a, words[1:])
	if err != nil {
		return usageError("%v", err)
	}
	c, err := connect(ctx, "cli")
	if err != nil {
		return err
	}
	defer c.close()
	if _, ok := args["project"]; !ok && a.Params.Properties["project"] != nil {
		if p := here(ctx, c); p != "" {
			args["project"] = p
		}
	}
	// An agent reads the answer itself and gets the short form unless it asks;
	// a person's answer is complete.
	ask := args
	if !c.agent() {
		ask = wantFull(name, args)
	}
	raw, err := c.call(ctx, name, ask)
	if err != nil {
		return report(err)
	}
	var probe struct {
		ID, Status, Approval, Run string
		Format                    string
	}
	_ = json.Unmarshal(raw, &probe)
	// A job started inside this process has to finish before it exits.
	project, _ := args["project"].(string)
	run := ""
	switch {
	case strings.HasPrefix(probe.Format, "crimson-run/") && !jobs.Terminal(probe.Status):
		run = probe.ID
	case a.Params.Properties["wait"] != nil && a.Effect != actions.Read && probe.Run != "" && !jobs.Terminal(probe.Status):
		run = probe.Run
	case name == "approve" && probe.Run != "":
		var ap struct{ Project, Run string }
		_ = json.Unmarshal(raw, &ap)
		run, project = ap.Run, ap.Project
	}
	if run != "" && !c.remote() {
		rec, err := follow(ctx, c, project, run, false)
		if err != nil {
			return report(err)
		}
		switch {
		case name == "approve":
		case probe.Format != "":
			raw, _ = json.Marshal(rec)
		default:
			if raw, err = c.call(ctx, "get_run", map[string]any{"project": project, "run": run}); err != nil {
				return report(err)
			}
		}
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	printJSON(v)
	if probe.Status == "pending" && probe.Approval != "" {
		return &exitErr{exitPending, "waiting for the owner's approval: " + probe.Approval}
	}
	return nil
}

// here returns the project containing the working directory, if any.
func here(ctx context.Context, c conn) string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, project.ManifestName)); err == nil {
			real, err := project.Canonical(dir)
			if err != nil {
				return ""
			}
			if !c.agent() {
				_, _ = c.call(ctx, "project_open", map[string]any{"path": real})
			}
			return real
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

func cmdShort(ctx context.Context, name string, words []string) error {
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	proj := fl.String("p", "", "project name, id or folder")
	fl.StringVar(proj, "project", "", "project name, id or folder")
	asJSON := fl.Bool("json", false, "print JSON")
	isolation := fl.Bool("isolation", false, "doctor: test the isolation from the inside")
	noWait := fl.Bool("no-wait", false, "do not follow the run (needs a running server)")
	followLog := fl.Bool("f", false, "follow")
	example := fl.String("example", "", "start from an example")
	listExamples := fl.Bool("list", false, "list examples")
	pos, err := flags(fl, words)
	if err != nil {
		return err
	}
	arg := func(what string) (string, error) {
		if len(pos) < 1 {
			return "", usageError("crimson %s %s", name, what)
		}
		return pos[0], nil
	}

	switch name {
	case "actions":
		list := actions.Actions(os.Getenv("CRIMSON_AGENT") == "" && os.Getenv("CRIMSON_TOKEN") == "")
		if len(pos) == 1 {
			for _, a := range list {
				if a.Name == pos[0] {
					printJSON(a)
					return nil
				}
			}
			return usageError("there is no action %q", pos[0])
		}
		if *asJSON {
			printJSON(list)
			return nil
		}
		var rows [][]string
		for _, a := range list {
			rows = append(rows, []string{a.Name, a.Effect, a.Summary})
		}
		table(rows)
		return nil
	}

	c, err := connect(ctx, "cli")
	if err != nil {
		return err
	}
	defer c.close()
	if *proj == "" {
		*proj = here(ctx, c)
	}
	needProject := func() error {
		if *proj == "" {
			return usageError("name the project with -p (crimson projects)")
		}
		return nil
	}
	call := func(action string, args map[string]any, v any) error {
		if err := decode(ctx, c, action, args, v); err != nil {
			return report(err)
		}
		return nil
	}

	switch name {
	case "projects":
		var out struct {
			Projects []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Path string `json:"path"`
			} `json:"projects"`
		}
		if err := call("projects", nil, &out); err != nil {
			return err
		}
		if *asJSON {
			printJSON(out.Projects)
			return nil
		}
		var rows [][]string
		for _, p := range out.Projects {
			rows = append(rows, []string{p.ID, p.Name, p.Path})
		}
		table(rows)
	case "new":
		if *listExamples {
			var out struct {
				Examples []struct{ ID, Name, Domain, Description string }
			}
			if err := call("projects", nil, &out); err != nil {
				return err
			}
			var rows [][]string
			for _, e := range out.Examples {
				rows = append(rows, []string{e.ID, e.Domain, e.Name})
			}
			table(rows)
			return nil
		}
		title, err := arg("NAME [--example ID]")
		if err != nil {
			return err
		}
		var out struct{ ID, Name, Path string }
		if err := call("project_create", map[string]any{"name": title, "example": *example}, &out); err != nil {
			return err
		}
		fmt.Println(out.Path)
	case "open":
		dir, err := arg("DIR")
		if err != nil {
			return err
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		var out struct {
			ID, Name, Path string
			Legacy         bool
		}
		if err := call("project_open", map[string]any{"path": abs}, &out); err != nil {
			return err
		}
		fmt.Printf("%s  %s  %s\n", out.ID, out.Name, out.Path)
		if out.Legacy {
			fmt.Println("This folder has no crimson.json yet; crimson do migrate adds one without changing other files.")
		}
	case "studies":
		if err := needProject(); err != nil {
			return err
		}
		var out []struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Operation string `json:"operation"`
			Error     string `json:"error,omitempty"`
		}
		if err := call("studies", map[string]any{"project": *proj}, &out); err != nil {
			return err
		}
		if *asJSON {
			printJSON(out)
			return nil
		}
		var rows [][]string
		for _, s := range out {
			rows = append(rows, []string{s.ID, s.Operation, s.Title, s.Error})
		}
		table(rows)
	case "run":
		if err := needProject(); err != nil {
			return err
		}
		target, err := arg("STUDY|OPERATION [key=value ...]")
		if err != nil {
			return err
		}
		a, _ := actions.Get("run")
		args, err := parseArgs(a, append([]string{"--operation", target}, pos[1:]...))
		if err != nil {
			return usageError("%v", err)
		}
		if _, isOp := op.Get(target); !isOp {
			delete(args, "operation")
			args["study"] = target
		}
		args["project"] = *proj
		if *noWait && !c.remote() {
			return usageError("--no-wait needs a running server (crimson serve or crimson app)")
		}
		raw, err := c.call(ctx, "run", wantFull("run", args))
		if err != nil {
			return report(err)
		}
		var pending struct{ Approval, Status string }
		_ = json.Unmarshal(raw, &pending)
		if pending.Approval != "" {
			printJSON(json.RawMessage(raw))
			return &exitErr{exitPending, "waiting for the owner's approval: " + pending.Approval}
		}
		var rec jobs.Record
		if err := json.Unmarshal(raw, &rec); err != nil {
			return err
		}
		if *noWait {
			fmt.Println(rec.ID)
			return nil
		}
		fctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		done, err := follow(fctx, c, *proj, rec.ID, *asJSON)
		if errors.Is(err, context.Canceled) && c.remote() {
			fmt.Fprintf(os.Stderr, "\nStill running on the server: crimson logs %s -p %s -f\n", rec.ID, *proj)
			return nil
		}
		if err != nil {
			return report(err)
		}
		return show(done, *asJSON)
	case "runs":
		if err := needProject(); err != nil {
			return err
		}
		var out []jobs.Summary
		if err := call("runs", map[string]any{"project": *proj}, &out); err != nil {
			return err
		}
		if *asJSON {
			printJSON(out)
			return nil
		}
		var rows [][]string
		for _, r := range out {
			rows = append(rows, []string{r.ID, r.Status, r.Check, r.Created.Local().Format("Jan 2 15:04"), r.Title})
		}
		table(rows)
	case "jobs":
		var out []any
		if err := call("jobs", nil, &out); err != nil {
			return err
		}
		printJSON(out)
	case "logs", "result", "cancel":
		if err := needProject(); err != nil {
			return err
		}
		run, err := arg("RUN")
		if err != nil {
			return err
		}
		args := map[string]any{"project": *proj, "run": run}
		switch name {
		case "cancel":
			var out any
			return call("cancel", args, &out)
		case "result":
			var rec jobs.Record
			if err := call("get_run", args, &rec); err != nil {
				return err
			}
			return show(&rec, *asJSON)
		}
		if *followLog {
			_, err := follow(ctx, c, *proj, run, false)
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		offset := 0.0
		for {
			var out struct {
				Text string
				Next float64
			}
			if err := call("run_log", map[string]any{"project": *proj, "run": run, "offset": offset}, &out); err != nil {
				return err
			}
			if out.Text == "" {
				return nil
			}
			fmt.Print(out.Text)
			offset = out.Next
		}
	case "capabilities":
		if len(pos) == 1 {
			var out any
			if err := call("capability", map[string]any{"operation": pos[0]}, &out); err != nil {
				return err
			}
			printJSON(out)
			return nil
		}
		var out struct{ Operations []actions.Capability }
		if err := call("capabilities", nil, &out); err != nil {
			return err
		}
		if *asJSON {
			printJSON(out.Operations)
			return nil
		}
		var rows [][]string
		for _, o := range out.Operations {
			state := "ready"
			if len(o.Missing) > 0 {
				state = "needs tools"
			}
			rows = append(rows, []string{o.ID, state, o.Title})
		}
		table(rows)
	case "doctor":
		if *isolation {
			return checkIsolation(call, *asJSON)
		}
		var out struct {
			Tools []struct {
				ID      string            `json:"id"`
				Name    string            `json:"name"`
				Domain  string            `json:"domain,omitempty"`
				Version string            `json:"version,omitempty"`
				Path    string            `json:"path,omitempty"`
				Problem string            `json:"problem,omitempty"`
				Found   bool              `json:"found"`
				Install map[string]string `json:"install,omitempty"`
			} `json:"tools"`
			Sandbox string `json:"sandbox"`
		}
		if err := call("tools", map[string]any{"refresh": true}, &out); err != nil {
			return err
		}
		if *asJSON {
			printJSON(out)
			return nil
		}
		fmt.Printf("Crimson %s\nIsolation: %s\n\n", crimson.Version, out.Sandbox)
		var rows [][]string
		for _, t := range out.Tools {
			info := t.Version
			if !t.Found {
				var how []string
				for _, k := range sortedKeys(t.Install) {
					how = append(how, k+": "+t.Install[k])
				}
				info = strings.Join(how, "; ")
				if info == "" {
					info = t.Problem
				}
			}
			state := "missing"
			if t.Found {
				state = "ok"
			}
			rows = append(rows, []string{state, t.Name, info})
		}
		table(rows)
	}
	return nil
}

// show prints a run's outcome.
func show(r *jobs.Record, asJSON bool) error {
	if asJSON {
		printJSON(r)
	} else {
		fmt.Printf("\n%s  %s  %s\n", r.ID, r.Status, r.Title)
		if r.Error != nil {
			fmt.Println("Error:", r.Error.Message)
		}
		var rows [][]string
		for _, n := range sortedKeys(r.Metrics) {
			m := r.Metrics[n]
			v := m.Text
			if v == "" {
				v = strconv.FormatFloat(float64(m.Value), 'g', 6, 64)
			}
			rows = append(rows, []string{"  " + n, v, m.Unit})
		}
		table(rows)
		for _, c := range r.Checks {
			fmt.Printf("  check %s: %s (expected %s, got %s)\n", c.Name, c.Status, c.Expected, c.Actual)
		}
		for _, w := range r.Warnings {
			fmt.Println("  warning:", w)
		}
		for _, v := range r.Views {
			fmt.Printf("  view %d: %s (%s)\n", v.Index, v.Title, v.Type)
		}
	}
	if r.Status != jobs.Succeeded && jobs.Terminal(r.Status) || r.Check == "fail" {
		return &exitErr{exitFailed, ""}
	}
	return nil
}

// backend offers actions to the MCP bridge.
type backend struct{ c conn }

func (b backend) Tools(context.Context) ([]mcp.Tool, error) {
	var out []mcp.Tool
	for _, a := range actions.Actions(false) {
		out = append(out, mcp.Tool{Name: a.Name, Description: mcpText(a), InputSchema: a.Input})
	}
	return out, nil
}

// mcpText is a tool's description, and whether calling it asks the owner.
func mcpText(a actions.ActionInfo) string {
	if a.Asks == "always" {
		return a.Description + " Always asks the owner first."
	}
	return a.Description
}

func (b backend) Call(ctx context.Context, name string, raw json.RawMessage) (any, error) {
	if a, ok := actions.Get(name); !ok || a.PersonOnly {
		return nil, mcp.ErrNoTool
	}
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, errors.New("arguments must be a JSON object")
		}
	}
	out, err := b.c.call(ctx, name, args)
	if err != nil {
		return nil, &mcp.Error{Code: codeOf(err), Msg: err.Error()}
	}
	return out, nil
}

// cmdMCP always acts as an agent: the bridge exists for models.
func cmdMCP(ctx context.Context, args []string) error {
	name := "mcp"
	if len(args) == 2 && args[0] == "--agent" {
		name = args[1]
	} else if len(args) != 0 {
		return usageError("crimson mcp [--agent NAME]")
	}
	if os.Getenv("CRIMSON_TOKEN") == "" {
		if _, ok := running(ctx); ok {
			// Make a token for this bridge so the server sees an agent.
			w, err := openWorkspace()
			if err != nil {
				return err
			}
			secret, forget, err := w.SessionToken(name)
			if err != nil {
				return err
			}
			defer forget()
			os.Setenv("CRIMSON_TOKEN", secret)
		} else {
			os.Setenv("CRIMSON_AGENT", name)
		}
	}
	c, err := connect(ctx, "mcp")
	if err != nil {
		return err
	}
	defer c.close()
	if !c.agent() {
		return errors.New("the MCP bridge needs an agent identity")
	}
	return mcp.Serve(ctx, os.Stdin, os.Stdout, crimson.Version, backend{c})
}
