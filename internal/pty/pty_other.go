//go:build !linux

package pty

import (
	"errors"
	"os"
	"syscall"
)

func Open() (controller, tty *os.File, err error) {
	return nil, nil, errors.New("the terminal needs Linux")
}

// Resize tells the programs on f how large their window is.
func Resize(*os.File, int, int) error { return nil }

func Attr() *syscall.SysProcAttr { return nil }
