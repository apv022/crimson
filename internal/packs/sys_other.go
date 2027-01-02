//go:build !linux

package packs

import (
	"fmt"
	"runtime"
)

func freeSpace(string) (int64, bool) { return 0, false }

func flush(string) error { return nil }

func host(m *Manifest) error {
	return fmt.Errorf("its programs are for %s and this computer is %s-%s", m.Arch, runtime.GOOS, runtime.GOARCH)
}
