// Command crimson is the engineering workbench: desktop app, headless
// server, Sol app, command line and MCP bridge in one binary.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/apv022/crimson"
	_ "github.com/apv022/crimson/internal/adapters/all"
	"github.com/apv022/crimson/internal/desktop"
	"github.com/apv022/crimson/internal/solapp"
)

const usage = `Crimson, an engineering workbench.

Usage:
  crimson app                       open the window (keeps jobs running after it closes)
  crimson serve [flags]             headless server with the web interface
  crimson stop                      stop the background server

  crimson projects                  list projects
  crimson new NAME [--example ID]   create a project (crimson new --list for examples)
  crimson open DIR                  add an existing folder
  crimson studies -p PROJECT        list studies
  crimson run STUDY -p PROJECT      run a study and follow it
  crimson runs -p PROJECT           run history
  crimson logs RUN -p PROJECT [-f]  solver output
  crimson result RUN -p PROJECT     metrics, checks and files of a run
  crimson cancel RUN -p PROJECT

  crimson capabilities [OPERATION]  what can run here, and its parameters
  crimson setup [--packs DIR]       unpack the solver packs (crimson setup --list)
  crimson doctor                    solver tools found and how to get the rest
  crimson doctor --isolation        try to break out of the isolation, and print what happened
  crimson actions [ACTION]          the typed commands behind all of this
  crimson do ACTION [--name value]  call any action (JSON result)

  crimson token add|revoke|list     tokens for agents
  crimson skills [install DIR]      instructions for agents, one per area
  crimson mcp                       Model Context Protocol bridge on stdio
  crimson sol-install DIR           write the Sol app folder
  crimson version
  crimson licenses                  licence and third-party notices

Set CRIMSON_AGENT to act as an agent: risky actions then wait for approval.
`

// exit codes
const (
	exitError   = 1
	exitUsage   = 2
	exitPending = 3 // waiting for the owner's approval
	exitFailed  = 4 // the run finished without succeeding
)

type exitErr struct {
	code int
	msg  string
}

func (e *exitErr) Error() string { return e.msg }

func usageError(format string, a ...any) error {
	return &exitErr{exitUsage, fmt.Sprintf(format, a...)}
}

func main() {
	// The Sol daemon starts the app's executable with no arguments.
	args := os.Args[1:]
	if len(args) == 0 && os.Getenv("SOL_APP_LISTEN") != "" {
		args = []string{"sol"}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, args)
	stop()
	if err != nil {
		var e *exitErr
		if errors.As(err, &e) {
			if e.msg != "" {
				fmt.Fprintln(os.Stderr, "crimson:", e.msg)
			}
			os.Exit(e.code)
		}
		fmt.Fprintln(os.Stderr, "crimson:", err)
		os.Exit(exitError)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		if desktop.Available && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "") {
			return cmdApp(ctx, nil)
		}
		fmt.Print(usage)
		return nil
	}
	name, rest := args[0], args[1:]
	switch name {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Println("crimson", crimson.Version)
		return nil
	case "licenses", "licences":
		fmt.Print(crimson.Licenses())
		return nil
	case "app":
		return cmdApp(ctx, rest)
	case "serve":
		return cmdServe(ctx, rest)
	case "stop":
		return cmdStop()
	case "sol":
		return cmdSol(ctx)
	case "sol-install":
		return cmdSolInstall(rest)
	case "setup":
		return cmdSetup(ctx, rest)
	case "token":
		return cmdToken(ctx, rest)
	case "skills":
		return cmdSkills(rest)
	case "mcp":
		return cmdMCP(ctx, rest)
	case "do":
		return cmdDo(ctx, rest)
	case "projects", "new", "open", "studies", "run", "runs", "logs", "result", "cancel", "capabilities", "doctor", "actions", "jobs":
		return cmdShort(ctx, name, rest)
	}
	return usageError("unknown command %q (crimson help)", name)
}

func cmdSolInstall(args []string) error {
	if len(args) != 1 {
		return usageError("crimson sol-install DIR")
	}
	dir := args[0]
	manifest, err := solapp.ManifestJSON(crimson.Version)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	bin, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	icon, err := crimson.Icon()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, f := range map[string]struct {
		data []byte
		mode os.FileMode
	}{"app.json": {manifest, 0o644}, "crimson": {bin, 0o755}, "icon.svg": {icon, 0o644}} {
		path := filepath.Join(dir, name)
		tmp := path + ".new"
		if err := os.WriteFile(tmp, f.data, f.mode); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	fmt.Printf("Wrote the Sol app to %s. Install it with:\n  sol app install %s\n", dir, dir)
	return nil
}

// cmdToken is agent_token, agent_revoke and agents in the words people know.
func cmdToken(ctx context.Context, args []string) error {
	help := usageError("crimson token add NAME | revoke NAME | list")
	if len(args) == 0 || (args[0] == "list") != (len(args) == 1) || len(args) > 2 {
		return help
	}
	c, err := connect(ctx, "cli")
	if err != nil {
		return err
	}
	defer c.close()
	switch args[0] {
	case "list":
		var out struct {
			Agents []struct {
				Agent, Kind, Level string
				Tokens             []struct{ Session bool }
			}
		}
		if err := decode(ctx, c, "agents", nil, &out); err != nil {
			return report(err)
		}
		for _, a := range out.Agents {
			if len(a.Tokens) > 0 {
				fmt.Println(a.Agent)
			}
		}
		return nil
	case "add", "revoke":
		raw, err := c.call(ctx, map[string]string{"add": "agent_token", "revoke": "agent_revoke"}[args[0]], map[string]any{"agent": args[1]})
		if err != nil {
			return report(err)
		}
		var out struct{ Token, Note, Approval string }
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		if out.Approval != "" {
			return &exitErr{exitPending, "waiting for the owner's approval: " + out.Approval}
		}
		if out.Token != "" {
			fmt.Println(out.Token)
			fmt.Fprintln(os.Stderr, out.Note)
		}
		return nil
	}
	return help
}

// flags parses a command's flags wherever they appear among its arguments.
func flags(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, &exitErr{exitUsage, ""}
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func printJSON(v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	_, _ = os.Stdout.Write(numberLists.ReplaceAllFunc(b.Bytes(), func(list []byte) []byte {
		return append(append([]byte("["), bytes.Join(bytes.Fields(list[1:len(list)-1]), []byte(" "))...), ']')
	}))
}

// numberLists finds lists that hold only numbers, to print each on one line. A
// string cannot match: inside one, a line break is written as \n.
var numberLists = regexp.MustCompile(`\[\n(?:\s+(?:-?[0-9][0-9.eE+-]*|null),?\n)+\s*\]`)

func table(rows [][]string) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	for _, r := range rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	w.Flush()
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
