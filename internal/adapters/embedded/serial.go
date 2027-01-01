package embedded

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

func init() {
	op.Register(op.Func{S: op.Spec{ID: "serial.monitor", Domain: domain, Title: "Record a serial port", Risk: op.Hardware,
		Summary: "Listens to a real device on a serial port for a given time and plots the numbers it prints. It can send one line first. Opening the port restarts many Arduino boards.",
		Params: schema.Obj(portField(), baudField(), pretendField(),
			schema.F("duration", schema.Qty("Listen for", "s").With("10 s").Range(0.01, 24*3600)),
			schema.F("lines", schema.Int("Stop after lines").With(0).AtLeast(0).Doc("0 means the whole time.")),
			schema.F("send", schema.Str("Send first").Doc("Text sent once the port is open; \\n and \\r are understood."))),
		Metrics:     serialMetrics,
		Assumptions: []string{"8 data bits, no parity, 1 stop bit, no flow control.", "Times are when this computer read the data, so they include USB and scheduling delays of some milliseconds."}},
		F: monitor})
}

func portField() schema.Field {
	return schema.R("port", schema.Str("Port").Doc("For example /dev/ttyACM0, /dev/ttyUSB0 or a name in /dev/serial/by-id."))
}

func baudField() schema.Field {
	return schema.F("baud", schema.Int("Baud rate").With(9600))
}

func pretendField() schema.Field {
	return schema.F("simulated", schema.Bool("Simulated port").With(false).Doc("The port is a pseudo-terminal (/dev/pts/N) of a simulator, not a device.").Adv())
}

var (
	deviceRe = regexp.MustCompile(`^/dev/(tty(USB|ACM|AMA|S|GS|mxc|SAC|THS)\d{1,3}|rfcomm\d{1,3})$`)
	linkRe   = regexp.MustCompile(`^/dev/serial/by-(id|path)/[A-Za-z0-9_.:+@-]+$`)
	ptsRe    = regexp.MustCompile(`^/dev/pts/\d{1,6}$`)
)

// port checks a port name and returns the device behind it. Nothing is opened.
func port(env *op.Env) (string, error) {
	name := env.Str("port")
	dev := name
	if linkRe.MatchString(name) {
		real, err := filepath.EvalSymlinks(name)
		if err != nil {
			return "", noPort(name)
		}
		dev = real
	}
	if env.Bool("simulated") {
		if !ptsRe.MatchString(dev) {
			return "", fmt.Errorf("port: a simulated port is a pseudo-terminal such as /dev/pts/3, not %q", name)
		}
	} else if !deviceRe.MatchString(dev) {
		return "", fmt.Errorf("port: %q is not a serial port", name)
	}
	st, err := os.Lstat(dev)
	if err != nil {
		return "", noPort(name)
	}
	if st.Mode()&os.ModeCharDevice == 0 {
		return "", fmt.Errorf("port: %q is not a serial port", name)
	}
	return dev, nil
}

// noPort names the ports that do exist, by listing /dev only.
func noPort(name string) error {
	var have []string
	for _, p := range []string{"/dev/serial/by-id/*", "/dev/ttyACM*", "/dev/ttyUSB*", "/dev/ttyAMA*"} {
		found, _ := filepath.Glob(p)
		have = append(have, found...)
	}
	if len(have) == 0 {
		return fmt.Errorf("there is no port %s, and no USB serial device is connected", name)
	}
	return fmt.Errorf("there is no port %s; connected: %s", name, strings.Join(have, ", "))
}

func monitor(ctx context.Context, env *op.Env) (*op.Result, error) {
	dev, err := port(env)
	if err != nil {
		return nil, err
	}
	baud := env.Int("baud")
	if !slices.Contains(baudRates(), baud) {
		return nil, fmt.Errorf("baud: %d is not a standard rate (%s)", baud, strings.Trim(fmt.Sprint(baudRates()), "[]"))
	}
	f, restore, err := openSerial(dev, baud)
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("no permission to open %s; on most systems you need to be in the group dialout (Ubuntu, Debian) or uucp (Arch)", dev)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dev, err)
	}
	defer f.Close()
	defer restore()
	env.Logf("listening to %s at %d baud", dev, baud)
	if s := env.Str("send"); s != "" {
		s = strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t", `\\`, `\`).Replace(s)
		_ = f.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(f, s); err != nil {
			return nil, fmt.Errorf("sending to %s: %w", dev, err)
		}
		env.Logf("sent %d bytes", len(s))
	}
	limit := env.Int("lines")
	total := time.Duration(env.Float("duration") * float64(time.Second))
	start := time.Now()
	r := &op.Result{}
	var sp splitter
	buf := make([]byte, 4096)
	logged := 0
	for time.Since(start) < total && (limit == 0 || len(sp.lines) < limit) {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		_ = f.SetReadDeadline(time.Now().Add(min(100*time.Millisecond, total-time.Since(start))))
		n, err := f.Read(buf)
		at := time.Since(start).Seconds()
		for _, b := range buf[:n] {
			sp.add(at, b)
		}
		for ; logged < len(sp.lines) && env.Log != nil; logged++ {
			fmt.Fprintln(env.Log, sp.lines[logged].text)
		}
		env.Report(at/total.Seconds(), fmt.Sprintf("%d lines", len(sp.lines)))
		if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			if errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) || errors.Is(err, syscall.ENXIO) {
				r.Warnings = append(r.Warnings, fmt.Sprintf("the device disconnected after %.1f s", at))
				break
			}
			return nil, fmt.Errorf("reading %s: %w", dev, err)
		}
	}
	sp.flush()
	if limit > 0 && len(sp.lines) > limit {
		sp.lines = sp.lines[:limit]
	}
	if sp.total == 0 {
		r.Warnings = append(r.Warnings, "nothing was received; check the baud rate and that the device is printing")
	}
	return r, report(env, r, sp.lines, sp.total, "Time")
}
