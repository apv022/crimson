package cfd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

// OpenFOAM refuses paths that hold spaces or quotes, which project folders
// often do ("Lid-driven cavity"). Such runs work in a temporary folder with a
// plain name, and the results are moved back when they end.
const unsafeInPath = " \t\n\"'"

func plainPath(run func(context.Context, *op.Env) (*op.Result, error)) func(context.Context, *op.Env) (*op.Result, error) {
	return func(ctx context.Context, env *op.Env) (*op.Result, error) {
		if !strings.ContainsAny(env.Work, unsafeInPath) {
			return run(ctx, env)
		}
		base := os.TempDir()
		if strings.ContainsAny(base, unsafeInPath) {
			base = "/tmp"
		}
		tmp, err := os.MkdirTemp(base, "crimson-foam-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		if err := copyTree(env.Work, tmp); err != nil {
			return nil, err
		}
		real := env.Work
		env.Work = tmp
		res, runErr := run(ctx, env)
		env.Work = real
		// Keep what was computed even when the run failed or was cancelled.
		if err := copyTree(tmp, real); err != nil {
			return res, errors.Join(runErr, err)
		}
		return res, runErr
	}
}

// copyTree copies folders and regular files. Links are left out: nothing a
// solver writes may point outside its run.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(dst, 0o700)
		case d.Type().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(dst, b, 0o644)
		}
		return nil
	})
}
