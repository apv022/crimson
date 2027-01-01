package embedded

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/adapters/adaptertest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/pty"
)

type params = map[string]any

func TestRisks(t *testing.T) {
	for id, want := range map[string]op.Risk{"avr.build": op.Code, "avr.simulate": op.Code, "arduino.build": op.Code, "serial.monitor": op.Hardware, "avr.flash": op.Hardware} {
		if o, ok := op.Get(id); !ok || o.Spec().Risk != want {
			t.Errorf("%s has the wrong risk", id)
		}
	}
}

func TestSerialExample(t *testing.T) {
	b, runs := adaptertest.Example(t, "serial")
	r := runs["sensor"]
	for _, c := range r.Checks {
		t.Logf("%s %s, got %s: %s", c.Metric, c.Expected, c.Actual, c.Status)
	}
	if v := b.View(r, "temp"); v.Plot == nil || len(v.Plot.Series[0].X) != 100 || v.Plot.Y.Unit != "degC" {
		t.Fatal("no plot of the temperature")
	}
	if !strings.Contains(b.View(r, "Serial output").Text, "temp=") || !bytes.HasPrefix(b.Artifact(r, "serial.csv"), []byte("time_s,text\n0.1")) {
		t.Fatal("no serial output")
	}
	var tools []string
	for _, s := range r.Solvers {
		if s.Version == "" {
			t.Errorf("no version for %s", s.Name)
		}
		tools = append(tools, s.Name+" "+s.Version)
	}
	t.Log(tools)
}

const uart = `#include <avr/io.h>
#include <avr/interrupt.h>
#include <avr/sleep.h>
#include <util/delay.h>
static void put(char c) { while (!(UCSR0A & _BV(UDRE0))) ; UDR0 = c; }
static void puts_(const char *s) { while (*s) put(*s++); }
static void setup(void) { UBRR0 = F_CPU / 16 / 9600 - 1; UCSR0B = _BV(TXEN0) | _BV(RXEN0); }
static void stop(void) { while (!(UCSR0A & _BV(UDRE0))) ; cli(); sleep_enable(); sleep_cpu(); }
`

func TestSimulatedPinsAndInput(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("avr.simulate")
	// Fast PWM on timer 0: 16 MHz / 64 / 256 = 976.5625 Hz, high for 64 of
	// 256 counts, which is 25 %.
	b.Write("fw/main.c", uart+`int main(void) {
  setup(); DDRD = _BV(PD6); OCR0A = 63; TCCR0A = _BV(COM0A1) | _BV(WGM01) | _BV(WGM00); TCCR0B = _BV(CS01) | _BV(CS00);
  for (;;) if (UCSR0A & _BV(RXC0)) { char c = UDR0; put(c >= 'a' && c <= 'z' ? c - 32 : c); }
}
`)
	r := b.Run(jobs.Succeeded, "avr.simulate", params{"dir": "fw", "duration": "500 ms", "pins": []any{"d6"}, "input": `hello board\n`})
	if f := b.Metric(r, "pin_d6_frequency"); math.Abs(f-976.5625) > 0.01 {
		t.Fatal(f)
	}
	if d := b.Metric(r, "pin_d6_duty"); math.Abs(d-25) > 0.01 {
		t.Fatal(d)
	}
	if text := b.View(r, "Serial output").Text; !strings.Contains(text, "HELLO BOARD") {
		t.Fatal(text)
	}
	if b.Metric(r, "stopped") != 0 || math.Abs(b.Metric(r, "simulated_time")-0.5) > 1e-4 {
		t.Fatalf("%+v", r.Metrics)
	}
	// The firmware file of a build runs without its source.
	built := b.Run(jobs.Succeeded, "avr.build", params{"dir": "fw"})
	b.Write("fw.elf", string(b.Artifact(built, "out/firmware.elf")))
	r = b.Run(jobs.Succeeded, "avr.simulate", params{"firmware": "fw.elf", "duration": "10 ms"})
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "nothing was printed") {
		t.Fatal(r.Warnings)
	}
	if n, err := checkHex(b.Artifact(built, "out/firmware.hex")); err != nil || float64(n) != b.Metric(built, "flash_used") {
		t.Fatal(n, err)
	}
}

func TestFirmwareProblems(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("avr.simulate")
	b.Write("fw/main.c", "#include <avr/io.h>\nint main(void) {\n  PORTZ = 1;\n}\n")
	r := b.Run(jobs.Failed, "avr.build", params{"dir": "fw"})
	if d := b.Diagnostic(r, "PORTZ"); d.File != "fw/main.c" || d.Line != 3 {
		t.Fatalf("%+v", d)
	}
	b.Write("fw/main.c", "#include <avr/io.h>\nvolatile char big[3000];\nint main(void) { big[0] = 1; for (;;) ; }\n")
	r = b.Run(jobs.Failed, "avr.build", params{"dir": "fw"})
	if !strings.Contains(r.Error.Message, "does not fit in the RAM") {
		t.Fatal(r.Error.Message)
	}
	b.Write("fw/main.c", "#include <avr/io.h>\n#include <avr/pgmspace.h>\nconst char big[32000] PROGMEM = {1};\nconst char more[2000] PROGMEM = {1};\nint main(void) { PORTB = pgm_read_byte(&big[PINB]) + pgm_read_byte(&more[PINB]); for (;;) ; }\n")
	r = b.Run(jobs.Failed, "avr.build", params{"dir": "fw"})
	if !strings.Contains(r.Error.Message, "flash") {
		t.Fatal(r.Error.Message)
	}
	r = b.Run(jobs.Failed, "avr.build", params{"dir": "fw", "mcu": "atmega9999"})
	if r.Error.Message == "" {
		t.Fatal(r.Error)
	}
	r = b.Run(jobs.Failed, "avr.build", params{"dir": "fw", "mcu": "-fplugin=x"})
	if !strings.Contains(r.Error.Message, "not an AVR processor") {
		t.Fatal(r.Error.Message)
	}
	b.Write("bad.elf", "this is not firmware")
	b.Run(jobs.Failed, "avr.simulate", params{"firmware": "bad.elf"})
	// A crash: the program jumps to the end of memory and runs off it.
	b.Write("fw/main.c", uart+"int main(void) { setup(); puts_(\"go\\n\"); ((void (*)(void))0x3fff)(); stop(); }\n")
	r = b.Run(jobs.Failed, "avr.simulate", params{"dir": "fw", "duration": "1 s"})
	if !strings.Contains(r.Error.Message, "crashed") || !strings.Contains(b.Log(r), "program address 0x") {
		t.Fatal(r.Error.Message)
	}
	// A long simulation can be cancelled.
	b.Write("fw/main.c", "#include <avr/io.h>\nint main(void) { DDRB = 1; for (;;) PORTB ^= 1; }\n")
	run := b.Submit("avr.simulate", params{"dir": "fw", "duration": "600 s"})
	time.Sleep(1500 * time.Millisecond)
	if err := b.Manager.Cancel(b.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	if r := b.Wait(run.ID); r.Status != jobs.Cancelled {
		t.Fatal(r.Status)
	}
}

func TestArduino(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("arduino.build")
	sketch := "void setup() {\n  Serial.begin(9600);\n}\n\nvoid loop() {\n  hello();\n  delay(100);\n}\n\nvoid hello() {\n  Serial.println(\"n=1\");\n}\n"
	b.Write("Hello/Hello.ino", sketch)
	// No core for this board anywhere: the answer says how to get it.
	r := b.Run(jobs.Failed, "arduino.build", params{"dir": "Hello", "fqbn": "nosuch:core:board"})
	if r.Error.Code != "missing_tool" || !strings.Contains(r.Error.Message, "arduino-cli core install nosuch:core") {
		t.Fatalf("%+v", r.Error)
	}
	b.Write("Other/x.ino", sketch)
	r = b.Run(jobs.Failed, "arduino.build", params{"dir": "Other"})
	if !strings.Contains(r.Error.Message, "Other.ino") {
		t.Fatal(r.Error.Message)
	}
	if _, err := os.Stat(systemCore); err != nil {
		t.Skip("no Arduino core installed")
	}
	r = b.Run(jobs.Succeeded, "arduino.build", params{"dir": "Hello"})
	if v := b.Metric(r, "flash_used"); v < 1000 || v > 4000 {
		t.Fatal(v)
	}
	t.Log(r.Assumptions, r.Solvers)
	if n, err := checkHex(b.Artifact(r, "out/Hello.ino.hex")); err != nil || float64(n) != b.Metric(r, "flash_used") {
		t.Fatal(n, err)
	}
	// The sketch runs on the simulated board.
	if b.Manager.Missing(mustSpec(t, "avr.simulate")) == nil {
		b.Write("hello.elf", string(b.Artifact(r, "out/Hello.ino.elf")))
		sim := b.Run(jobs.Succeeded, "avr.simulate", params{"firmware": "hello.elf", "duration": "1.05 s"})
		if p := b.Metric(sim, "n_period"); math.Abs(p-0.1) > 0.001 {
			t.Fatal(p)
		}
	}
	b.Write("Hello/Hello.ino", strings.Replace(sketch, "delay(100)", "dely(100)", 1))
	r = b.Run(jobs.Failed, "arduino.build", params{"dir": "Hello"})
	if d := b.Diagnostic(r, "dely"); d.File != "Hello/Hello.ino" || d.Line != 7 {
		t.Fatalf("%+v", d)
	}
}

func mustSpec(t *testing.T, id string) op.Spec {
	t.Helper()
	o, ok := op.Get(id)
	if !ok {
		t.Fatal(id)
	}
	return o.Spec()
}

// device is a pretend serial device: the test holds the far end.
func device(t *testing.T) (*os.File, string) {
	t.Helper()
	far, near, err := pty.Open()
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { far.Close(); near.Close() })
	return far, near.Name()
}

func TestMonitor(t *testing.T) {
	b := adaptertest.New(t)
	far, name := device(t)
	// The device answers "go" with five readings, 50 ms apart.
	go func() {
		line, _ := bufio.NewReader(far).ReadString('\n')
		if line != "go\n" {
			fmt.Fprintf(far, "error=1 %q\r\n", line)
			return
		}
		for i := range 5 {
			fmt.Fprintf(far, "volts=%.1fV, count=%d\r\n", 1.5+0.1*float64(i), i)
			time.Sleep(50 * time.Millisecond)
		}
	}()
	r := b.Run(jobs.Succeeded, "serial.monitor", params{"port": name, "simulated": true, "baud": 115200, "duration": "20 s", "lines": 5, "send": `go\n`})
	if b.Metric(r, "volts_mean") < 1.699 || b.Metric(r, "volts_mean") > 1.701 || b.Metric(r, "count_last") != 4 || r.Metrics["volts_max"].Unit != "V" {
		t.Fatalf("%+v\n%s", r.Metrics, b.Log(r))
	}
	if p := b.Metric(r, "count_period"); p < 0.03 || p > 0.2 {
		t.Fatal(p)
	}
	if log := b.Log(r); !strings.Contains(log, "volts=1.9V, count=4") {
		t.Fatal(log)
	}
	// Silence is a warning; cancelling works while waiting.
	r = b.Run(jobs.Succeeded, "serial.monitor", params{"port": name, "simulated": true, "duration": "200 ms"})
	if len(r.Warnings) != 1 {
		t.Fatal(r.Warnings)
	}
	run := b.Submit("serial.monitor", params{"port": name, "simulated": true, "duration": "1000 s"})
	time.Sleep(300 * time.Millisecond)
	if err := b.Manager.Cancel(b.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	if r := b.Wait(run.ID); r.Status != jobs.Cancelled {
		t.Fatal(r.Status)
	}
	// Only serial ports, and a terminal only when it is said to be one.
	for _, p := range []params{
		{"port": name}, {"port": "/dev/sda"}, {"port": "/dev/ttyACM0/../sda"}, {"port": "/etc/passwd"}, {"port": "/dev/tty1"},
		{"port": "/dev/ttyUSB987"}, {"port": "/dev/ttyUSB987", "simulated": true}, {"port": name, "simulated": true, "baud": 1234},
	} {
		if r := b.Run(jobs.Failed, "serial.monitor", p); !strings.Contains(r.Error.Message, "port") && !strings.Contains(r.Error.Message, "baud") {
			t.Errorf("%v: %s", p, r.Error.Message)
		}
	}
}

func TestMonitorDisconnect(t *testing.T) {
	b := adaptertest.New(t)
	far, near, err := pty.Open()
	if err != nil {
		t.Skip(err)
	}
	name := near.Name()
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(far, "x=1\n")
		time.Sleep(200 * time.Millisecond)
		near.Close()
		far.Close()
	}()
	r := b.Run(jobs.Succeeded, "serial.monitor", params{"port": name, "simulated": true, "duration": "30 s"})
	if b.Metric(r, "x_last") != 1 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "disconnected") {
		t.Fatal(r.Warnings, r.Metrics)
	}
}

// bootloader answers like the STK500v1 bootloader of an Arduino Uno, with
// its flash in memory.
func bootloader(rw io.ReadWriter, signature [3]byte, flash []byte) {
	rd := bufio.NewReader(rw)
	need := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(rd, b); err != nil {
			return nil
		}
		return b
	}
	addr := 0
	for {
		cmd, err := rd.ReadByte()
		if err != nil {
			return
		}
		var answer []byte
		switch cmd {
		case 0x30, 0x50, 0x51: // sync, enter and leave programming mode
		case 0x41: // get parameter
			need(1)
			answer = []byte{3}
		case 0x42: // set device
			need(20)
		case 0x45: // set extended parameters
			need(5)
		case 0x55: // load address, in words
			a := need(2)
			if a == nil {
				return
			}
			addr = 2 * (int(a[0]) | int(a[1])<<8)
		case 0x56: // universal command
			need(4)
			answer = []byte{0}
		case 0x64: // program page
			h := need(3)
			if h == nil {
				return
			}
			copy(flash[addr:], need(int(h[0])<<8|int(h[1])))
		case 0x74: // read page
			h := need(3)
			if h == nil {
				return
			}
			answer = append(answer, flash[addr:addr+(int(h[0])<<8|int(h[1]))]...)
		case 0x75: // read signature
			answer = signature[:]
		default:
			_, _ = rw.Write([]byte{0x15})
			continue
		}
		if end, err := rd.ReadByte(); err != nil || end != 0x20 {
			_, _ = rw.Write([]byte{0x15})
			continue
		}
		_, _ = rw.Write(append(append([]byte{0x14}, answer...), 0x10))
	}
}

func TestFlashSimulatedBoard(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("avr.flash")
	image := bytes.Repeat([]byte{0x0c, 0x94, 0x34, 0x12, 0x55}, 60)
	var text strings.Builder
	record := func(kind byte, at int, data []byte) {
		rec := append([]byte{byte(len(data)), byte(at >> 8), byte(at), kind}, data...)
		var sum byte
		for _, x := range rec {
			sum += x
		}
		fmt.Fprintf(&text, ":%s\n", strings.ToUpper(hex.EncodeToString(append(rec, -sum))))
	}
	for at := 0; at < len(image); at += 16 {
		record(0, at, image[at:min(at+16, len(image))])
	}
	record(1, 0, nil)
	b.Write("fw.hex", text.String())

	far, name := device(t)
	flash := bytes.Repeat([]byte{0xff}, 32<<10)
	go bootloader(far, [3]byte{0x1e, 0x95, 0x0f}, flash)
	p := params{"firmware": "fw.hex", "port": name, "simulated": true}
	r := b.Run(jobs.Succeeded, "avr.flash", p)
	if b.Metric(r, "bytes_written") != float64(len(image)) || b.Metric(r, "verified") != 1 {
		t.Fatalf("%+v\n%s", r.Metrics, b.Log(r))
	}
	if !bytes.Equal(flash[:len(image)], image) {
		t.Fatal("the board holds something else")
	}

	// A different chip: nothing is written.
	far2, name2 := device(t)
	other := bytes.Repeat([]byte{0xff}, 32<<10)
	go bootloader(far2, [3]byte{0x1e, 0x98, 0x01}, other)
	r = b.Run(jobs.Failed, "avr.flash", params{"firmware": "fw.hex", "port": name2, "simulated": true})
	if !bytes.Equal(other, bytes.Repeat([]byte{0xff}, len(other))) {
		t.Fatal("wrote to the wrong chip")
	}
	b.Write("broken.hex", strings.Replace(text.String(), "0C94", "0C95", 1))
	r = b.Run(jobs.Failed, "avr.flash", params{"firmware": "broken.hex", "port": name, "simulated": true})
	if !strings.Contains(r.Error.Message, "checksum") {
		t.Fatal(r.Error.Message)
	}
}

func TestParse(t *testing.T) {
	names := func(lines ...string) string {
		var in []reading
		for i, l := range lines {
			in = append(in, reading{float64(i), l})
		}
		var out []string
		for _, s := range parse(in) {
			out = append(out, fmt.Sprint(s.name, s.unit, s.v))
		}
		return strings.Join(out, " ")
	}
	for want, lines := range map[string][]string{
		"temp[21.5 22] hum%[40 41]": {"Temp: 21.5  Hum=40%", "Temp: 22  Hum=41%"},
		"value[1 -2.5]":             {"1", "-2.5e0"},
		"value_1[1 3] value_2[2 4]": {"1,2", "3,4"},
		"time[0 1] volts[3.3 3.4]":  {"time,volts", "0,3.3", "1,3.4"},
		"value_3v3[3.2]":            {"3v3x", "_3v3=3.2"},
		"":                          {"hello world", "", "=3"},
		"a[1e+06]":                  {"a=1e6", "a=inf"},
	} {
		if got := names(lines...); got != want {
			t.Errorf("%q: %q, not %q", lines, got, want)
		}
	}
}
