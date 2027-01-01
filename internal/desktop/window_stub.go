//go:build !desktop || !linux

package desktop

// Available reports whether this build can open a window.
const Available = false

// Run always fails: this build has no window support.
func Run(url, title string) error { return ErrUnavailable }

// Close does nothing in this build.
func Close() {}
