package jobs

import (
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/apv022/crimson/internal/schema"
)

type schemaT = schema.Schema

func startTime(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return ""
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return ""
	}
	return f[19]
}

func self() *Owner {
	pid := os.Getpid()
	return &Owner{PID: pid, Start: startTime(pid)}
}

func alive(o *Owner) bool {
	if o == nil || o.PID <= 0 {
		return false
	}
	if o.Start != "" {
		return startTime(o.PID) == o.Start
	}
	err := syscall.Kill(o.PID, 0)
	return err == nil || err == syscall.EPERM
}
