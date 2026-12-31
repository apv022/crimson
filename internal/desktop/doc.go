// Package desktop opens one native Linux window that shows Crimson's web
// interface with the system WebKitGTK. It uses no third-party Go modules.
//
// The GTK code is compiled only with the "desktop" build tag:
//
//	go build -tags desktop ./cmd/crimson      # needs libgtk-3-dev, libwebkit2gtk-4.1-dev
//	CGO_ENABLED=0 go build ./cmd/crimson      # headless: Run returns ErrUnavailable
package desktop

import "errors"

var (
	// ErrUnavailable means the binary was built without the desktop tag.
	ErrUnavailable = errors.New("this build has no window; open the printed address in a browser")
	// ErrNoDisplay means there is no X11 or Wayland display to open a window on.
	ErrNoDisplay = errors.New("no display is available")
	// ErrPageCrashed means the web process kept crashing and Run gave up.
	ErrPageCrashed = errors.New("the web process crashed repeatedly")
)
