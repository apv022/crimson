package embedded

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/adapters/programming"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

func init() {
	tools.Define(tools.Def{ID: "avrdude", Name: "AVRDUDE", Binaries: []string{"avrdude"}, VersionArgs: []string{"-?"}, VersionRe: `avrdude version (\d[\d.]*)`,
		License: "GPL-2.0", Homepage: "https://github.com/avrdudes/avrdude", Domain: domain, Install: map[string]string{"apt": "avrdude", "pacman": "avrdude"}})
	op.Register(op.Func{S: op.Spec{ID: "avr.flash", Domain: domain, Title: "Write firmware to a board", Risk: op.Hardware, Needs: []string{"avrdude"},
		Summary: "Replaces the program on a real board through its serial bootloader with AVRDUDE, then reads it back to verify. The program that was there is lost. Fuses, lock bits and the bootloader are never touched.",
		Params: schema.Obj(schema.R("firmware", schema.FilePath("Firmware", ".hex")), portField(),
			schema.F("mcu", schema.Str("Processor").With("atmega328p").Doc("The board must report the same signature, or nothing is written.")),
			schema.F("programmer", schema.Pick("Bootloader", "arduino", "wiring", "avr109").Doc("arduino: Uno and Nano; wiring: Mega 2560; avr109: Leonardo and Micro.")),
			schema.F("baud", schema.Int("Baud rate").With(115200).Doc("115200 for an Uno, 57600 for older Nanos.")), pretendField()),
		Metrics: []op.MetricDoc{{Name: "bytes_written", Unit: "B", Description: "Size of the program written"}, {Name: "verified", Description: "1 when the board returned the same bytes"}}},
		F: flash})
}

var (
	wroteRe  = regexp.MustCompile(`(\d+) bytes of flash written`)
	verifyRe = regexp.MustCompile(`(\d+) bytes of flash verified`)
)

func flash(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer programming.Cleanup(env)
	chip, err := mcu(env)
	if err != nil {
		return nil, err
	}
	file, err := safepath.Clean(env.Str("firmware"))
	if err != nil {
		return nil, err
	}
	image, err := env.Read(file, 4<<20)
	if err != nil {
		return nil, err
	}
	size, err := checkHex(image)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	t, err := env.Tool("avrdude")
	if err != nil {
		return nil, err
	}
	dev, err := port(env)
	if err != nil {
		return nil, err
	}
	// The name in -U is split at colons, so give the file a plain one.
	if _, err := env.Write(".crimson/firmware.hex", image); err != nil {
		return nil, err
	}
	device := sandbox.Device{Path: dev, As: "/dev/crimson-board"}
	env.Logf("writing %d bytes to the %s on %s", size, chip, dev)
	r := &op.Result{}
	wrote, verified := 0.0, false
	exit, err := programming.Run(ctx, env, t, sandbox.Cmd{Devices: []sandbox.Device{device},
		// -D: a bootloader erases page by page. No -F: a wrong signature stops it.
		Args: []string{"-p", chip, "-c", env.Str("programmer"), "-P", env.Sandbox.DeviceName(device), "-b", strconv.Itoa(env.Int("baud")), "-D", "-U", "flash:w:.crimson/firmware.hex:i"}}, func(l string) {
		if m := wroteRe.FindStringSubmatch(l); m != nil {
			wrote, _ = strconv.ParseFloat(m[1], 64)
		}
		verified = verified || verifyRe.MatchString(l)
	})
	if err != nil {
		return nil, err
	}
	r.Set("bytes_written", op.M(wrote, "B", "Size of the program written"))
	r.Set("verified", op.M(map[bool]float64{true: 1}[verified && exit == nil], "", "1 when the board returned the same bytes"))
	if exit != nil {
		return r, exit
	}
	if !verified {
		return r, errors.New("AVRDUDE did not report that the program was verified")
	}
	return r, nil
}

// checkHex validates an Intel HEX file before it goes anywhere near a board,
// and returns how many bytes it holds.
func checkHex(b []byte) (int, error) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	total, ended := 0, false
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if ended {
			return 0, fmt.Errorf("line %d comes after the end record", n)
		}
		rec, err := hex.DecodeString(strings.TrimPrefix(line, ":"))
		if line[0] != ':' || err != nil || len(rec) < 5 || len(rec) != int(rec[0])+5 {
			return 0, fmt.Errorf("line %d is not Intel HEX", n)
		}
		var sum byte
		for _, x := range rec {
			sum += x
		}
		if sum != 0 {
			return 0, fmt.Errorf("line %d has a wrong checksum", n)
		}
		switch rec[3] {
		case 0:
			total += int(rec[0])
		case 1:
			ended = true
		}
	}
	if !ended || total == 0 {
		return 0, errors.New("the file holds no complete program")
	}
	return total, sc.Err()
}
