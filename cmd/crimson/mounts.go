package main

import (
	"github.com/apv022/crimson/internal/actions"
	"github.com/apv022/crimson/internal/server"
)

// mounts are the interactive services offered to the owner.
func mounts(core *actions.Core) (list []server.Mount, terminal bool, close func()) {
	return nil, false, func() {}
}
