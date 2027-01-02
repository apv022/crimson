package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/apv022/crimson/internal/packs"
)

// openWindow shows the workbench from the headless program: in Crimson's own
// window when crimson-desktop is here and can run, else in the browser, and
// where there is no screen it prints the address.
func openWindow(ctx context.Context, link string) error {
	if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		if self, err := os.Executable(); err == nil {
			if real, err := filepath.EvalSymlinks(self); err == nil {
				self = real
			}
			program := filepath.Join(filepath.Dir(self), "crimson-desktop")
			if env, ok := windowEnv(ctx, program); ok {
				cmd := exec.CommandContext(ctx, program, "app")
				cmd.Env, cmd.Stdout, cmd.Stderr = env, os.Stdout, os.Stderr
				return cmd.Run()
			}
		}
		if p, err := exec.LookPath("xdg-open"); err == nil {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			if exec.CommandContext(ctx, p, link).Run() == nil {
				return nil
			}
		}
	}
	fmt.Println("Open Crimson in a browser:\n  " + link)
	return nil
}

// windowEnv finds out with which libraries the window program starts: the
// system's own, which know its graphics driver, or the desktop pack's.
func windowEnv(ctx context.Context, program string) ([]string, bool) {
	if st, err := os.Stat(program); err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	starts := func(env []string) bool {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, "version")
		cmd.Env = env
		return cmd.Run() == nil
	}
	env := os.Environ()
	if starts(env) {
		return env, true
	}
	_, _, extra, ok := packs.Open().Tool("window")
	if !ok {
		return nil, false
	}
	env = append(env, extra...)
	return env, starts(env)
}
