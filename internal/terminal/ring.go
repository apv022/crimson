package terminal

import "sync"

// ring keeps the last bytes of a session's output with their offsets.
type ring struct {
	mu    sync.Mutex
	limit int
	data  []byte
	end   uint64 // offset after the last byte
	more  chan struct{}
	done  bool
}

func newRing(limit int) *ring { return &ring{limit: limit, more: make(chan struct{})} }

func (r *ring) wake() {
	close(r.more)
	r.more = make(chan struct{})
}

func (r *ring) write(p []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data = append(r.data, p...)
	r.end += uint64(len(p))
	if len(r.data) > 2*r.limit { // compact rarely, so writes stay cheap
		r.data = append(r.data[:0], r.data[len(r.data)-r.limit:]...)
	}
	r.wake()
}

func (r *ring) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	r.wake()
}

// read returns up to n bytes after offset from. Output that is no longer kept
// is skipped. more is closed when there is something new.
func (r *ring) read(from uint64, n int) (data []byte, next uint64, more <-chan struct{}, ended bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := min(len(r.data), r.limit)
	start := r.end - uint64(kept)
	if from < start || from > r.end {
		from = start
	}
	have := r.data[len(r.data)-int(r.end-from):]
	have = have[:min(len(have), n)]
	return append([]byte(nil), have...), from + uint64(len(have)), r.more, r.done
}
