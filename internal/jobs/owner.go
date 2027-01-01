package jobs

import (
	"os"

	"github.com/apv022/crimson/internal/proc"
	"github.com/apv022/crimson/internal/schema"
)

type schemaT = schema.Schema

func self() *Owner {
	pid := os.Getpid()
	return &Owner{PID: pid, Start: proc.Start(pid)}
}

func alive(o *Owner) bool { return o != nil && proc.Alive(o.PID, o.Start) }
