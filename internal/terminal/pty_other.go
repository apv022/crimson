//go:build !linux

package terminal

import (
	"errors"
	"os"
	"syscall"
)

func openPTY() (controller, tty *os.File, err error) {
	return nil, nil, errors.New("the terminal needs Linux")
}

func resize(*os.File, int, int) error { return nil }

func ttyAttr() *syscall.SysProcAttr { return nil }
