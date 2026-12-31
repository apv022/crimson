//go:build desktop && linux

package desktop

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdlib.h>
#include "window.h"
*/
import "C"

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"
)

// GTK must stay on one OS thread. Locking in init pins the main goroutine to
// the process's main thread before main starts.
func init() { runtime.LockOSThread() }

// Run opens the window, loads pageURL and blocks until the window is closed.
// Call it once, from the main goroutine; run servers in other goroutines.
//
// Only pages on pageURL's own origin load in the window. A link the user
// clicks to any other http(s) or mailto address opens in the system browser.
func Run(pageURL, title string) error {
	u, err := url.Parse(pageURL)
	if err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("window: need a plain http(s) URL")
	}

	cApp := C.CString(filepath.Base(os.Args[0]))
	cURL := C.CString(u.String())
	cOrigin := C.CString(u.Scheme + "://" + u.Host)
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cApp))
	defer C.free(unsafe.Pointer(cURL))
	defer C.free(unsafe.Pointer(cOrigin))
	defer C.free(unsafe.Pointer(cTitle))

	switch C.ww_run(cApp, cURL, cOrigin, cTitle) {
	case C.WW_NO_DISPLAY:
		return ErrNoDisplay
	case C.WW_PAGE_CRASHED:
		return ErrPageCrashed
	}
	return nil
}

// Close closes the window and makes Run return. It is safe to call from any
// goroutine, for example a SIGTERM handler.
func Close() { C.ww_close() }

// Available reports whether this build can open a window.
const Available = true
