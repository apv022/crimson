package programming

import (
	"context"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/tools"
)

// The embedded adapters compile C too, and share these.

// Run executes a tool and passes each line of output to scan. A tool that
// ran and failed is reported as exit, anything else as err.
func Run(ctx context.Context, env *op.Env, t *tools.Tool, c sandbox.Cmd, scan func(line string)) (exit *op.ExitError, err error) {
	return run(ctx, env, t, c, scan)
}

// Scanner collects messages of GCC, its linker, Make and CMake, which ran in
// base (relative to the working folder).
func Scanner(env *op.Env, base string, out *[]op.Diagnostic) func(line string) {
	return ccScanner(env, base, out)
}

// Failure describes a failed build by its first error.
func Failure(diag []op.Diagnostic, exit *op.ExitError) error { return buildError(diag, exit) }

// Count counts errors and warnings.
func Count(diag []op.Diagnostic) (errs, warns int) { return count(diag) }

// Cleanup drops compiler caches from the working folder.
func Cleanup(env *op.Env) { cleanup(env) }
