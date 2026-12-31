package jobs

import (
	"os"
	"strings"
	"sync"
	"time"
)

// logWriter appends to output.log, stops growing it past a cap and hands
// new text to a callback in small batches.
type logWriter struct {
	mu      sync.Mutex
	f       *os.File
	size    int64
	full    bool
	pending strings.Builder
	start   int64
	timer   *time.Timer
	emit    func(offset int64, text string)
}

func newLogWriter(path string, emit func(int64, string)) (*logWriter, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &logWriter{f: f, size: st.Size(), emit: emit}, nil
}

// Write implements io.Writer.
func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil || w.full {
		return len(p), nil
	}
	data := p
	if w.size+int64(len(p)) > maxLogBytes {
		data = []byte("[crimson] the log reached its size limit; later output was dropped\n")
		w.full = true
	}
	if w.pending.Len() == 0 {
		w.start = w.size
	}
	n, err := w.f.Write(data)
	w.size += int64(n)
	if w.pending.Len() < 64<<10 {
		w.pending.Write(data[:n])
	}
	if w.timer == nil {
		w.timer = time.AfterFunc(150*time.Millisecond, w.flush)
	}
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *logWriter) flush() {
	w.mu.Lock()
	text, off := w.pending.String(), w.start
	w.pending.Reset()
	w.timer = nil
	w.mu.Unlock()
	if text != "" && w.emit != nil {
		w.emit(off, strings.ToValidUTF8(text, "?"))
	}
}

// Close flushes and closes the file.
func (w *logWriter) Close() {
	w.mu.Lock()
	if w.timer != nil {
		w.timer.Stop()
	}
	w.mu.Unlock()
	w.flush()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
}
