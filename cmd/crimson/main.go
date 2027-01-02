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
		return cmdToken(rest)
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

func cmdToken(args []string) error {
	w, err := openWorkspace()
	if err != nil {
		return err
	}
	if os.Getenv("CRIMSON_AGENT") != "" || os.Getenv("CRIMSON_TOKEN") != "" {
		return usageError("agents cannot manage tokens")
	}
	if len(args) == 1 && args[0] == "list" {
		for _, a := range w.Agents() {
			fmt.Println(a)
		}
		return nil
	}
	if len(args) != 2 {
		return usageError("crimson token add NAME | revoke NAME | list")
	}
	switch args[0] {
	case "add":
		secret, err := w.NewToken(args[1])
		if err != nil {
			return err
		}
		fmt.Println(secret)
		fmt.Fprintln(os.Stderr, "Shown once. Give it to the agent as CRIMSON_TOKEN. A running server picks it up.")
		return nil
	case "revoke":
		return w.RevokeToken(args[1])
	}
	return usageError("crimson token add NAME | revoke NAME | list")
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
