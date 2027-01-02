//go:build linux && !amd64

package sandbox

// Crimson is packaged for amd64. Elsewhere bubblewrap works without a filter
// and the Landlock isolation, which needs one, is not offered.

const canFilter = false

type insn struct {
	Code   uint16
	Jt, Jf uint8
	K      uint32
}

type rules struct {
	Namespaces, Network, Trace, Signals, Changes, Truncate bool
	UID, GID                                               uint32
}

func buildFilter(rules) []insn { return nil }

const (
	nrPrlimit64        = 261
	nrSeccomp          = 277
	nrLandlockCreate   = 444
	nrLandlockAdd      = 445
	nrLandlockRestrict = 446
)

func supervise(int, *policy) {}
