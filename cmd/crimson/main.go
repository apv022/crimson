// Command crimson opens the Crimson engineering workbench for a project
// folder in your browser. Everything runs on this machine, on loopback.
//
//	crimson [project-folder]        open a project (default: current folder if it is one)
//	crimson new <folder>            create an empty project and open it
//	crimson example <folder>        copy the example project and open it
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/apv022/crimson"
	"github.com/apv022/crimson/internal/project"
	"github.com/apv022/crimson/internal/server"
)

func main() {
	port := flag.Int("port", 0, "loopback port (0 picks a free one)")
	noBrowser := flag.Bool("no-browser", false, "print the address instead of opening a browser")
	version := flag.Bool("version", false, "print the version")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Crimson %s: a local-first engineering workbench\n\n", crimson.Version)
		fmt.Fprintln(os.Stderr, "usage:")
		fmt.Fprintln(os.Stderr, "  crimson [flags] [project-folder]   open a project")
		fmt.Fprintln(os.Stderr, "  crimson [flags] new <folder>       create a project and open it")
		fmt.Fprintln(os.Stderr, "  crimson [flags] example <folder>   copy the example project and open it")
		fmt.Fprintln(os.Stderr, "\nflags:")
		flag.PrintDefaults()
		fmt.Fprintln(os.Stderr, "\nOptional solvers: python3 (scripts), SciPy (alternative spring solver), ngspice (circuits).")
		fmt.Fprintln(os.Stderr, "Environment: CRIMSON_PYTHON, NGSPICE_PATH, BROWSER.")
	}
	flag.Parse()
	if *version {
		fmt.Println("crimson", crimson.Version)
		return
	}

	solversDir, err := os.MkdirTemp("", "crimson-solvers-")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(solversDir)
	if err := server.CopyFS(crimson.Solvers(), solversDir); err != nil {
		fatal(err)
	}

	srv := server.New(crimson.Web(), crimson.Examples(), solversDir, crimson.Version)
	args := flag.Args()
	switch {
	case len(args) == 2 && args[0] == "new":
		if _, err := project.Create(args[1], ""); err != nil {
			fatal(err)
		}
		must(srv.OpenProject(args[1]))
	case len(args) == 2 && args[0] == "example":
		if entries, err := os.ReadDir(args[1]); err == nil && len(entries) > 0 {
			fatal(fmt.Errorf("%s already exists and is not empty", args[1]))
		}
		sub, _ := fs.Sub(crimson.Examples(), "rc-and-spring")
		must(server.CopyFS(sub, args[1]))
		must(srv.OpenProject(args[1]))
	case len(args) == 1:
		must(srv.OpenProject(args[0]))
	case len(args) == 0:
		if _, err := os.Stat(project.ManifestName); err == nil {
			must(srv.OpenProject("."))
		}
	default:
		flag.Usage()
		os.Exit(2)
	}

	ln, err := srv.Listen(*port)
	if err != nil {
		fatal(err)
	}
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fatal(err)
		}
	}()
	url := srv.URL()
	fmt.Printf("Crimson %s is running at\n  %s\nPress Ctrl+C to stop.\n", crimson.Version, url)
	if !*noBrowser {
		openBrowser(url)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	fmt.Println("\nStopping Crimson…")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

func openBrowser(url string) {
	candidates := [][]string{}
	if b := os.Getenv("BROWSER"); b != "" {
		candidates = append(candidates, []string{b, url})
	}
	candidates = append(candidates, []string{"xdg-open", url}, []string{"open", url})
	for _, c := range candidates {
		if p, err := exec.LookPath(c[0]); err == nil {
			cmd := exec.Command(p, c[1:]...)
			cmd.Stdout, cmd.Stderr = nil, nil
			if cmd.Start() == nil {
				go cmd.Wait()
				return
			}
		}
	}
	fmt.Println("(Could not open a browser; open the address above yourself.)")
}

func must(err error) {
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "crimson:", err)
	os.Exit(1)
}

