// Package pty opens pseudo-terminals: for shells, and as pretend serial
// devices in tests.
package pty

import (
	"errors"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

const (
	tiocgptn   = 0x80045430
	tiocsptlck = 0x40045431
	tiocswinsz = 0x5414
)

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

// Open returns both ends of a new pseudo-terminal. The controller is
// non-blocking, so reads end when it is closed and writes can time out.
func Open() (controller, tty *os.File, err error) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	var n, unlock int32
	if err := errors.Join(ioctl(uintptr(fd), tiocgptn, uintptr(unsafe.Pointer(&n))), ioctl(uintptr(fd), tiocsptlck, uintptr(unsafe.Pointer(&unlock)))); err != nil {
		syscall.Close(fd)
		return nil, nil, err
	}
	name := "/dev/pts/" + strconv.Itoa(int(n))
	tty, err = os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		syscall.Close(fd)
		return nil, nil, err
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), tty, nil
}

// Resize tells the programs on f how large their window is.
func Resize(f *os.File, cols, rows int) error {
	size := [4]uint16{uint16(rows), uint16(cols)}
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ierr error
	if err := c.Control(func(fd uintptr) { ierr = ioctl(fd, tiocswinsz, uintptr(unsafe.Pointer(&size))) }); err != nil {
		return err
	}
	return ierr
}

// Attr makes the process a session leader on its standard input.
func Attr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0, Pdeathsig: syscall.SIGKILL}
}
