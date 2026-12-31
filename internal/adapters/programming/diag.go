package programming

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
)

const maxDiags = 200

var (
	// main.c:3:10: error: message (GCC, Clang; the column may be missing)
	gccRe = regexp.MustCompile(`^(?:In file included from )?([^\s:][^:]*):(\d+)(?::(\d+))?: (fatal error|error|warning|note): (.*)$`)
	// main.c:(.text+0x1a): undefined reference to `f'
	ldRe = regexp.MustCompile(`^(?:\S*ld(?:\.\w+)?: )?(?:([^\s:][^:]*):(?:(\d+)|\(\S+\)): )?((?:undefined reference to|multiple definition of|cannot find) .*)$`)
	// make: *** [Makefile:3: all] Error 1
	makeRe = regexp.MustCompile(`^make(?:\[\d+\])?: \*\*\* (?:\[([^\]:]+):(\d+): [^\]]*\]|(.*?)\.  Stop\.)`)
	// Makefile:3: *** missing separator.  Stop.
	makefileRe = regexp.MustCompile(`^([^\s:]+):(\d+): \*\*\* (.*)$`)
	// CMake Error at CMakeLists.txt:4 (message):
	cmakeRe = regexp.MustCompile(`^CMake (Error|Warning)(?: \(dev\))? at ([^:]+):(\d+)(?: \((\w+)\))?:?$`)
	// ./main.go:5:2: message
	goRe = regexp.MustCompile(`^(?:vet: )?([^\s:][^:]*\.go):(\d+)(?::(\d+))?: (.*)$`)
)

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// ccScanner collects GCC, linker, Make and CMake messages.
func ccScanner(env *op.Env, base string, out *[]op.Diagnostic) func(string) {
	var cmake *op.Diagnostic // waiting for its message, on the next line
	return func(line string) {
		if cmake != nil {
			if text := strings.TrimSpace(line); text != "" {
				cmake.Message = text
				*out = append(*out, *cmake)
				cmake = nil
			}
			return
		}
		if m := gccRe.FindStringSubmatch(line); m != nil {
			sev := m[4]
			switch sev {
			case "fatal error":
				sev = "error"
			case "note":
				sev = "info"
			}
			*out = append(*out, op.Diagnostic{Severity: sev, Message: m[5], File: locate(env, base, m[1]), Line: atoi(m[2]), Column: atoi(m[3])})
			return
		}
		if m := makefileRe.FindStringSubmatch(line); m != nil {
			*out = append(*out, op.Diagnostic{Severity: "error", Message: m[3], File: locate(env, base, m[1]), Line: atoi(m[2])})
			return
		}
		if m := ldRe.FindStringSubmatch(line); m != nil {
			d := op.Diagnostic{Severity: "error", Message: m[3], Line: atoi(m[2])}
			if m[1] != "" {
				d.File = locate(env, base, m[1])
			}
			*out = append(*out, d)
			return
		}
		if m := cmakeRe.FindStringSubmatch(line); m != nil {
			cmake = &op.Diagnostic{Severity: strings.ToLower(m[1]), File: locate(env, base, m[2]), Line: atoi(m[3])}
			return
		}
		if m := makeRe.FindStringSubmatch(line); m != nil {
			// The compiler's own message says more; this is for other commands.
			if n, _ := count(*out); n == 0 {
				d := op.Diagnostic{Severity: "error", Message: strings.TrimPrefix(line, "make: *** "), Line: atoi(m[2])}
				if m[1] != "" {
					d.File = locate(env, base, m[1])
				}
				*out = append(*out, d)
			}
		}
	}
}

func goScanner(env *op.Env, base string, out *[]op.Diagnostic) func(string) {
	return func(line string) {
		if m := goRe.FindStringSubmatch(line); m != nil {
			*out = append(*out, op.Diagnostic{Severity: "error", Message: m[4], File: locate(env, base, m[1]), Line: atoi(m[2]), Column: atoi(m[3])})
		}
	}
}

func count(d []op.Diagnostic) (errs, warns int) {
	for _, x := range d {
		switch x.Severity {
		case "error":
			errs++
		case "warning":
			warns++
		}
	}
	return errs, warns
}

func limitDiags(d []op.Diagnostic) []op.Diagnostic {
	if len(d) > maxDiags {
		return d[:maxDiags]
	}
	return d
}
