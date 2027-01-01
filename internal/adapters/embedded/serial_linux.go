package embedded

import (
	"errors"
	"os"
	"slices"
	"syscall"
	"unsafe"
)

const tiocexcl = 0x540C

var speeds = map[int]uint32{
	1200: syscall.B1200, 2400: syscall.B2400, 4800: syscall.B4800, 9600: syscall.B9600, 19200: syscall.B19200, 38400: syscall.B38400,
	57600: syscall.B57600, 115200: syscall.B115200, 230400: syscall.B230400, 460800: syscall.B460800, 500000: syscall.B500000,
	921600: syscall.B921600, 1000000: syscall.B1000000, 2000000: syscall.B2000000,
}

func baudRates() []int {
	var out []int
	for b := range speeds {
		out = append(out, b)
	}
	slices.Sort(out)
	return out
}

func tty(fd uintptr, req uintptr, t *syscall.Termios) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(t))); e != 0 {
		return e
	}
	return nil
}

// openSerial opens a port in raw mode and returns how to put it back.
func openSerial(dev string, baud int) (*os.File, func(), error) {
	fd, err := syscall.Open(dev, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	var old syscall.Termios
	if err := tty(uintptr(fd), syscall.TCGETS, &old); err != nil {
		syscall.Close(fd)
		return nil, nil, errors.New("this is not a serial port")
	}
	// Refuse others while we listen; failing to is harmless.
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tiocexcl, 0)
	raw := old
	raw.Iflag, raw.Oflag, raw.Lflag = syscall.IGNBRK, 0, 0
	raw.Cflag = syscall.CS8 | syscall.CREAD | syscall.CLOCAL | speeds[baud]
	raw.Ispeed, raw.Ospeed = speeds[baud], speeds[baud]
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	if err := tty(uintptr(fd), syscall.TCSETS, &raw); err != nil {
		syscall.Close(fd)
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), dev)
	return f, func() {
		if c, err := f.SyscallConn(); err == nil {
			_ = c.Control(func(fd uintptr) { _ = tty(fd, syscall.TCSETS, &old) })
		}
	}, nil
}
