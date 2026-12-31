//go:build !linux

package embedded

import (
	"errors"
	"os"
)

func baudRates() []int { return []int{9600} }

func openSerial(string, int) (*os.File, func(), error) {
	return nil, nil, errors.New("serial ports are supported on Linux only")
}
