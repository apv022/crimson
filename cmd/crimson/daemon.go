package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/apv022/crimson"
	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/desktop"
	"github.com/apv022/crimson/internal/jsonx"
	"github.com/apv022/crimson/internal/server"
	"github.com/apv022/crimson/internal/solapp"
	"github.com/apv022/crimson/internal/workspace"
	"github.com/apv022/sol/sdk/go/sol"
)

const defaultListen = "127.0.0.1:7340"

func stateDir() (string, error) { return workspace.DefaultDir() }

func openWorkspace() (*workspace.Workspace, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	w, err := workspace.Open(dir)
	if err != nil {
		return nil, err
	}
	if v := os.Getenv("CRIMSON_PROJECTS"); v != "" {
		w.ProjectHome = v
	}
	return w, nil
}

// serverInfo is how other commands find a running server.
type serverInfo struct {
	URL     string `json:"url"`
	Token   string `json:"token"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

func infoPath(dir string) string { return filepath.Join(dir, "server.json") }

// running returns the server that answers for this state folder, if any.
func running(ctx context.Context) (*serverInfo, bool) {
	dir, err := stateDir()
	if err != nil {
		return nil, false
	}
	var info serverInfo
	if err := jsonx.ReadFile(infoPath(dir), &info); err != nil {
		return nil, false
	}
	// A server that was killed leaves this file behind, and by now another
	// program may listen on its port: do not send it the owner's key.
	if info.PID <= 0 || syscall.Kill(info.PID, 0) != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", info.URL+"api/v1/session", nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	return &info, res.StatusCode == http.StatusOK
}

// ownerSecret is kept between restarts so that browsers stay signed in.
func ownerSecret(dir string) (string, error) {
	path := filepath.Join(dir, "owner.key")
	b, err := os.ReadFile(path)
	if err == nil {
		if s := strings.TrimSpace(string(b)); len(s) > 20 {
			return s, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	s, err := server.NewSecret()
	if err != nil {
		return "", err
	}
	return s, jsonx.WriteBytes(path, []byte(s+"\n"), 0o600)
}

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func recoverAll(core *actions.Core) {
	for _, e := range core.Workspace.Projects() {
		if _, err := core.OpenProject(e.Path); err != nil {
			log.Printf("project %s: %v", e.Path, err)
		}
	}
}

func cmdServe(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fl.String("listen", defaultListen, "address to listen on")
	allowRemote := fl.Bool("allow-remote", false, "allow listening beyond this computer (plain HTTP: use a VPN, SSH or Sol)")
	quiet := fl.Bool("quiet", false, "do not print the sign-in link")
	var hosts, roots list
	fl.Var(&hosts, "allow-host", "another host name the server answers to (repeatable)")
	fl.Var(&roots, "root", "only open projects under this folder (repeatable)")
	if _, err := flags(fl, args); err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(*listen)
	if err != nil {
		return usageError("--listen: %v", err)
	}
	loopback := host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
	if !loopback && !*allowRemote {
		return usageError("listening on %s exposes the workbench to the network; add --allow-remote if you mean it", *listen)
	}
	w, err := openWorkspace()
	if err != nil {
		return err
	}
	w.Roots = roots
	if info, ok := running(ctx); ok {
		return fmt.Errorf("a server is already running at %s (crimson stop)", info.URL)
	}
	secret, err := ownerSecret(w.Dir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil && *listen == defaultListen {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	core := actions.New(w, crimson.Version)
	recoverAll(core)
	core.UnpackPending()

	extra := []string(hosts)
	if !loopback && host != "" && host != "0.0.0.0" && host != "::" {
		extra = append(extra, host)
	}
	mounts, terminal, closeMounts := mounts(core)
	auth := server.NewLocal(secret, server.Hosts(ln.Addr(), extra), w.AgentFor)
	srv := &http.Server{Handler: server.New(server.Options{Core: core, Web: crimson.Web(), Auth: auth, Mounts: mounts, Terminal: terminal, Mode: "local"}),
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, BaseContext: func(net.Listener) context.Context { return ctx }}

	_, port, _ := net.SplitHostPort(ln.Addr().String())
	local := "http://127.0.0.1:" + port + "/"
	if loopback && host != "localhost" && !net.ParseIP(host).Equal(net.IPv4(127, 0, 0, 1)) {
		local = "http://" + ln.Addr().String() + "/"
	}
	info := serverInfo{URL: local, Token: secret, PID: os.Getpid(), Version: crimson.Version}
	if err := jsonx.WriteFile(infoPath(w.Dir), info, 0o600); err != nil {
		return err
	}
	defer os.Remove(infoPath(w.Dir))
	if !*quiet {
		fmt.Fprintf(os.Stderr, "Crimson %s is running. Open:\n  %s?token=%s\n", crimson.Version, local, secret)
		if !loopback {
			fmt.Fprintf(os.Stderr, "Listening on %s without encryption.\n", ln.Addr())
		}
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		err = nil
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
	_ = srv.Close()
	closeMounts()
	core.Close(shut)
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

func cmdStop() error {
	info, ok := running(context.Background())
	if !ok {
		fmt.Println("No server is running.")
		return nil
	}
	p, err := os.FindProcess(info.PID)
	if err != nil {
		return err
	}
	return p.Signal(syscall.SIGTERM)
}

// background starts a detached server and waits until it answers, so that
// jobs keep running after the window closes.
func background(ctx context.Context) (*serverInfo, error) {
	if info, ok := running(ctx); ok {
		return info, nil
	}
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(dir, "server.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()
	cmd := exec.Command(self, "serve", "--quiet")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-exited:
			b, _ := os.ReadFile(logFile.Name())
			return nil, fmt.Errorf("the server did not start: %s", strings.TrimSpace(string(b)))
		case <-deadline:
			return nil, errors.New("the server did not answer within 10 seconds; see " + logFile.Name())
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
			if info, ok := running(ctx); ok {
				return info, nil
			}
		}
	}
}

func cmdApp(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return usageError("crimson app takes no arguments")
	}
	info, err := background(ctx)
	if err != nil {
		return err
	}
	link := info.URL + "?token=" + url.QueryEscape(info.Token)
	if desktop.Available {
		// The loader has used it by now, and programs that the window opens,
		// such as the browser, must not get the pack's libraries.
		_ = os.Unsetenv("LD_LIBRARY_PATH")
		go func() { <-ctx.Done(); desktop.Close() }()
		return desktop.Run(link, "Crimson")
	}
	return openWindow(ctx, link)
}

// cmdSol serves the workbench as a Sol app: Sol signs callers in.
func cmdSol(ctx context.Context) error {
	data := os.Getenv("SOL_APP_DATA")
	if data == "" || os.Getenv("SOL_APP_LISTEN") == "" {
		return usageError("crimson sol is started by the Sol daemon (sol app install)")
	}
	w, err := workspace.Open(filepath.Join(data, "state"))
	if err != nil {
		return err
	}
	core := actions.New(w, crimson.Version)
	recoverAll(core)
	core.UnpackPending()
	mounts, terminal, closeMounts := mounts(core)
	web := server.New(server.Options{Core: core, Web: crimson.Web(), Auth: solapp.Auth{}, Mounts: mounts, Terminal: terminal, Mode: "sol"})
	mux := http.NewServeMux()
	mux.Handle("/_sol/actions/", solapp.Actions(core))
	mux.Handle("/", web)
	err = sol.Serve(ctx, nil, mux)
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	closeMounts()
	core.Close(shut)
	return err
}
