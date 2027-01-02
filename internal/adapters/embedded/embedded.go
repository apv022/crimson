// Package embedded compiles AVR firmware, runs it on a simulated board, and
// talks to real boards over a serial port. Only the serial monitor and the
// flash operation touch hardware; both are op.Hardware and need the owner.
package embedded

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/adapters/programming"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

const domain = "embedded"

func init() {
	tools.Define(tools.Def{ID: "avr-gcc", Name: "avr-gcc", Binaries: []string{"avr-gcc"}, VersionArgs: []string{"-dumpversion"}, VersionRe: `(\d[\d.]*)`,
		License: "GPL-3.0 with runtime exception; avr-libc is modified BSD", Homepage: "https://avrdudes.github.io/avr-libc/", Domain: domain,
		Install: map[string]string{"apt": "gcc-avr avr-libc binutils-avr", "pacman": "avr-gcc avr-libc avr-binutils"},
		Check: func(t *tools.Tool) error {
			for _, b := range []string{"avr-objcopy", "avr-size"} {
				if _, err := os.Stat(filepath.Join(filepath.Dir(t.Path), b)); err != nil {
					return errors.New(b + " is missing next to avr-gcc")
				}
			}
			return nil
		}})
	tools.Define(tools.Def{ID: "simavr", Name: "simavr", Binaries: []string{"simavr", "run_avr"}, License: "GPL-3.0",
		Homepage: "https://github.com/buserror/simavr", Domain: domain,
		Install: map[string]string{"apt": "simavr libsimavr-dev", "pacman": "simavr (from the AUR)"},
		Setup: func(t *tools.Tool) {
			prefix := filepath.Dir(filepath.Dir(t.Path))
			t.Extra["include"] = filepath.Join(prefix, "include")
			t.Extra["lib"] = filepath.Join(prefix, "lib")
			t.ReadOnly = []string{t.Extra["include"], t.Extra["lib"]}
		},
		Check: func(t *tools.Tool) error {
			// Crimson drives the simulator's library, not the command.
			if _, err := os.Stat(filepath.Join(t.Extra["include"], "simavr", "sim_avr.h")); err != nil {
				return errors.New("its headers are missing")
			}
			t.Version = libVersion(t)
			return nil
		}})

	tools.Define(tools.Def{ID: "avr-board", Name: "Simulated board (ready-made, or built with gcc)", Binaries: []string{"gcc"}, VersionArgs: []string{"-dumpfullversion"}, VersionRe: `(\d[\d.]*)`,
		License: "AGPL-3.0", Domain: domain, Install: map[string]string{"apt": "build-essential", "pacman": "base-devel"}})

	op.Register(op.Func{S: op.Spec{ID: "avr.build", Domain: domain, Title: "Compile AVR firmware", Risk: op.Code, Needs: []string{"avr-gcc"},
		Summary: "Compiles the C and C++ files of a folder with avr-gcc into firmware (ELF and Intel HEX), and reports how much flash and RAM it needs.",
		Params:  schema.Obj(append([]schema.Field{schema.R("dir", sourceDir())}, buildFields()...)...), Metrics: sizeMetrics,
		Assumptions: []string{"RAM use counts static data only; the stack and the heap come on top."}},
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
			defer programming.Cleanup(env)
			r := &op.Result{}
			_, err := build(ctx, env, r)
			return r, err
		}})
}

// libVersion reads the version from the headers.
func libVersion(t *tools.Tool) string {
	b, err := os.ReadFile(filepath.Join(t.Extra["include"], "simavr", "sim_core_config.h"))
	if err != nil {
		return ""
	}
	if m := regexp.MustCompile(`CONFIG_SIMAVR_VERSION "([^"]+)"`).FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func sourceDir() *schema.Schema {
	return &schema.Schema{Type: schema.String, Title: "Source folder", Description: "Its .c, .cc and .cpp files are compiled together.", Format: schema.Dir}
}

func buildFields() []schema.Field {
	return []schema.Field{
		schema.F("mcu", schema.Str("Processor").With("atmega328p").Doc("As avr-gcc names it. The atmega328p is the one on an Arduino Uno or Nano.")),
		schema.F("clock", schema.Qty("Clock", "Hz").With("16 MHz").Range(1000, 32e6).Doc("Also given to the source as F_CPU.")),
		schema.F("optimize", schema.Pick("Optimization", "Os", "O1", "O2", "O3").Adv()),
		schema.F("defines", schema.ArrayOf("Definitions", schema.Str("")).Doc("NAME or NAME=value.").Adv()),
	}
}

var sizeMetrics = []op.MetricDoc{
	{Name: "flash_used", Unit: "B", Description: "Program memory used (code and initial data)"},
	{Name: "flash_percent", Unit: "%", Description: "Share of the processor's flash"},
	{Name: "ram_used", Unit: "B", Description: "Static data in RAM"},
	{Name: "ram_percent", Unit: "%", Description: "Share of the processor's RAM"},
	{Name: "warnings", Description: "Compiler warnings"},
}

var mcuRe = regexp.MustCompile(`^at(mega|tiny|xmega|90)[a-z0-9]{1,16}$`)

func mcu(env *op.Env) (string, error) {
	m := strings.ToLower(env.Str("mcu"))
	if !mcuRe.MatchString(m) {
		return "", fmt.Errorf("mcu: %q is not an AVR processor name such as atmega328p", env.Str("mcu"))
	}
	return m, nil
}

func beside(t *tools.Tool, name string) *tools.Tool {
	return &tools.Tool{Name: name, Path: filepath.Join(filepath.Dir(t.Path), name), ReadOnly: t.ReadOnly}
}

// build compiles the folder and returns the ELF file's path, relative to the
// working folder.
func build(ctx context.Context, env *op.Env, r *op.Result) (string, error) {
	chip, err := mcu(env)
	if err != nil {
		return "", err
	}
	src, err := safepath.Clean(env.Str("dir"))
	if err != nil {
		return "", err
	}
	cc, err := env.Tool("avr-gcc")
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(filepath.Join(env.Work, filepath.FromSlash(src)))
	if err != nil {
		return "", err
	}
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() && slices.Contains([]string{".c", ".cc", ".cpp", ".cxx", ".S"}, path.Ext(e.Name())) {
			files = append(files, "./"+path.Join(src, e.Name()))
		}
	}
	if len(files) == 0 {
		return "", fmt.Errorf("there are no C or C++ files in %s", src)
	}
	if err := os.MkdirAll(filepath.Join(env.Work, "out"), 0o755); err != nil {
		return "", err
	}
	opt := env.Str("optimize")
	if opt == "" {
		opt = "Os"
	}
	elf := "out/firmware.elf"
	args := []string{"-mmcu=" + chip, "-DF_CPU=" + strconv.FormatInt(int64(env.Float("clock")), 10) + "UL", "-" + opt, "-Wall", "-Wextra", "-g",
		"-fdebug-prefix-map=" + env.Work + "=.", "-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections", "-fdiagnostics-color=never"}
	var defines []string
	_ = env.Decode("defines", &defines)
	for _, d := range defines {
		args = append(args, "-D"+d)
	}
	args = append(append(args, "-o", elf), files...)
	env.Report(0.05, "compiling")
	var diag []op.Diagnostic
	full := ""
	scan := programming.Scanner(env, src, &diag)
	exit, err := programming.Run(ctx, env, cc, sandbox.Cmd{Args: append(args, "-lm"), Env: []string{"SOURCE_DATE_EPOCH=946684800"}}, func(l string) {
		if m := fullRe.FindStringSubmatch(l); m != nil {
			full = map[string]string{"data": "RAM", "text": "flash"}[m[1]]
		}
		scan(l)
	})
	r.Diagnostics = diag
	_, warns := programming.Count(diag)
	r.Set("warnings", op.M(float64(warns), "", "Compiler warnings"))
	if err != nil {
		return "", err
	}
	if exit != nil && full != "" {
		return "", fmt.Errorf("the firmware does not fit in the %s of the %s", full, chip)
	}
	if exit != nil {
		return "", programming.Failure(diag, exit)
	}
	if exit, err = programming.Run(ctx, env, beside(cc, "avr-objcopy"), sandbox.Cmd{Args: []string{"-O", "ihex", "-R", ".eeprom", "-R", ".fuse", "-R", ".lock", "-R", ".signature", elf, "out/firmware.hex"}}, nil); err != nil || exit != nil {
		return "", errors.Join(err, asError(exit))
	}
	return elf, sizes(ctx, env, cc, chip, elf, r)
}

func asError(exit *op.ExitError) error {
	if exit == nil {
		return nil
	}
	return exit
}

var (
	// The linker's words for a full memory, in old and new versions.
	fullRe    = regexp.MustCompile("(?:is not within region|region) `(data|text)'")
	sectionRe = regexp.MustCompile(`^(\.\w+)\s+(\d+)\s+\d+$`)
	defineRe  = regexp.MustCompile(`^#define (FLASHEND|RAMSTART|RAMEND) \(?(0x[0-9A-Fa-f]+|\d+)[UL]*\)?$`)
)

// sizes reports memory use against what the processor's header says it has.
func sizes(ctx context.Context, env *op.Env, cc *tools.Tool, chip, elf string, r *op.Result) error {
	section := map[string]float64{}
	exit, err := programming.Run(ctx, env, beside(cc, "avr-size"), sandbox.Cmd{Args: []string{"-A", elf}}, func(l string) {
		if m := sectionRe.FindStringSubmatch(l); m != nil {
			section[m[1]], _ = strconv.ParseFloat(m[2], 64)
		}
	})
	if err != nil || exit != nil {
		return errors.Join(err, asError(exit))
	}
	limits := map[string]int64{}
	log := env.Log
	env.Log = nil // hundreds of definitions
	exit, err = programming.Run(ctx, env, cc, sandbox.Cmd{Args: []string{"-mmcu=" + chip, "-E", "-dM", "-x", "c", "-include", "avr/io.h", "/dev/null"}}, func(l string) {
		if m := defineRe.FindStringSubmatch(l); m != nil {
			limits[m[1]], _ = strconv.ParseInt(m[2], 0, 64)
		}
	})
	env.Log = log
	if err != nil {
		return err
	}
	flash, ram := section[".text"]+section[".data"], section[".data"]+section[".bss"]+section[".noinit"]
	r.Set("flash_used", op.M(flash, "B", "Program memory used"))
	r.Set("ram_used", op.M(ram, "B", "Static data in RAM"))
	if exit != nil || limits["FLASHEND"] == 0 || limits["RAMEND"] == 0 {
		return nil
	}
	flashSize, ramSize := float64(limits["FLASHEND"]+1), float64(limits["RAMEND"]-limits["RAMSTART"]+1)
	r.Set("flash_percent", op.M(100*flash/flashSize, "%", "Share of the processor's flash"))
	r.Set("ram_percent", op.M(100*ram/ramSize, "%", "Share of the processor's RAM"))
	r.Add(op.TableView("Memory of the "+chip, []op.Column{{Name: "Memory"}, {Name: "Used", Unit: "B"}, {Name: "Available", Unit: "B"}, {Name: "Used", Unit: "%"}},
		[][]any{{"Flash", flash, flashSize, 100 * flash / flashSize}, {"RAM", ram, ramSize, 100 * ram / ramSize}}))
	if flash > flashSize {
		return fmt.Errorf("the firmware needs %.0f bytes of flash and the %s has %.0f", flash, chip, flashSize)
	}
	if ram > ramSize {
		return fmt.Errorf("the firmware needs %.0f bytes of RAM and the %s has %.0f", ram, chip, ramSize)
	}
	return nil
}
