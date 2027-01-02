//go:build unix && !linux

package sandbox

import "context"

// SelfTest has nothing to test outside Linux.
func (r *Runner) SelfTest(context.Context) []Tested {
	return []Tested{{Isolation: none, Problem: "isolation needs Linux"}}
}
