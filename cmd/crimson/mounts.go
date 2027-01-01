package main

import (
	"net/http"
	"os"

	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/lsp"
	"github.com/apv022/crimson/internal/server"
	"github.com/apv022/crimson/internal/terminal"
)

// mounts are the interactive services offered to the owner. Under Sol every
// caller is another device, so there the terminal needs the owner's setting.
func mounts(core *actions.Core) (list []server.Mount, terminalFor func(*http.Request) bool, close func()) {
	term := terminal.New(core, os.Getenv("SOL_APP_LISTEN") != "", terminal.Limits{})
	langs := lsp.New(core, lsp.Limits{})
	return []server.Mount{{Name: "terminal", Handler: term}, {Name: "lsp", Handler: langs}}, term.Offered, func() {
		term.Close()
		langs.Close()
	}
}
