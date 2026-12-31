package embedded

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/apv022/crimson/internal/adapters/programming"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/safepath"
	"github.com/apv022/crimson/internal/sandbox"
	"github.com/apv022/crimson/internal/schema"
	"github.com/apv022/crimson/internal/tools"
)

// systemCore is where Debian and Ubuntu install the AVR core
// (arduino-core-avr), which uses the system's avr-gcc.
const systemCore = "/usr/share/arduino/hardware/arduino"

func init() {
	tools.Define(tools.Def{ID: "arduino-cli", Name: "Arduino CLI", Binaries: []string{"arduino-cli"}, Glob: []string{"~/go/bin/arduino-cli", "~/bin/arduino-cli", "~/.local/bin/arduino-cli"},
		VersionArgs: []string{"version"}, VersionRe: `Version: (\S+)`, License: "GPL-3.0", Homepage: "https://docs.arduino.cc/arduino-cli/", Domain: domain,
		Install: map[string]string{"apt": "arduino-core-avr arduino-ctags, and arduino-cli from https://docs.arduino.cc/arduino-cli/installation/", "pacman": "arduino-cli"}})
	op.Register(op.Func{S: op.Spec{ID: "arduino.build", Domain: domain, Title: "Compile an Arduino sketch", Risk: op.Code, Needs: []string{"arduino-cli"},
		Summary: "Compiles a sketch with Arduino CLI, offline, using a core that is already installed. Crimson never downloads cores or libraries.",
		Params: schema.Obj(schema.R("dir", &schema.Schema{Type: schema.String, Title: "Sketch folder", Description: "Holds a .ino file with the folder's own name.", Format: schema.Dir}),
			schema.F("fqbn", schema.Str("Board").With("arduino:avr:uno").Doc("Fully qualified board name."))),
		Metrics: []op.MetricDoc{sizeMetrics[0], sizeMetrics[1], sizeMetrics[2], sizeMetrics[3], sizeMetrics[4]}},
		F: arduino})
}

var fqbnRe = regexp.MustCompile(`^[\w.-]+:[\w.-]+:[\w.-]+(:[\w.,=-]+)?$`)

// arduinoData is the user's own Arduino folder with installed cores.
func arduinoData() string {
	if v := os.Getenv("ARDUINO_DIRECTORIES_DATA"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".arduino15")
}

func arduino(ctx context.Context, env *op.Env) (*op.Result, error) {
	defer programming.Cleanup(env)
	fqbn := env.Str("fqbn")
	if !fqbnRe.MatchString(fqbn) {
		return nil, fmt.Errorf("fqbn: %q is not a board name such as arduino:avr:uno", fqbn)
	}
	src, err := safepath.Clean(env.Str("dir"))
	if err != nil {
		return nil, err
	}
	sketch := filepath.Base(src)
	if _, err := os.Stat(filepath.Join(env.Work, filepath.FromSlash(src), sketch+".ino")); err != nil {
		return nil, fmt.Errorf("%s has no %s.ino; a sketch needs a file with its folder's name", src, sketch)
	}
	t, err := env.Tool("arduino-cli")
	if err != nil {
		return nil, err
	}
	// Arduino CLI writes to its data folder, so it gets a private one with
	// the installed cores linked in.
	data, user := filepath.Join(env.Work, ".tmp", "arduino"), filepath.Join(env.Work, ".tmp", "sketchbook")
	for _, d := range []string{data, filepath.Join(user, "hardware"), filepath.Join(env.Work, ".tmp", "bin")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	c := sandbox.Cmd{Env: []string{"ARDUINO_DIRECTORIES_DATA=" + data, "ARDUINO_DIRECTORIES_DOWNLOADS=" + filepath.Join(data, "staging"), "ARDUINO_DIRECTORIES_USER=" + user,
		"ARDUINO_UPDATER_ENABLE_NOTIFICATION=false", "ARDUINO_BUILD_CACHE_PATH=" + filepath.Join(env.Work, ".tmp", "cache"), "SOURCE_DATE_EPOCH=946684800"}}
	args := []string{"compile", "--json", "--no-color", "--fqbn", fqbn, "--output-dir", filepath.Join(env.Work, "out")}
	own := arduinoData()
	if st, err := os.Stat(filepath.Join(own, "packages")); err == nil && st.IsDir() {
		c.ReadOnly = append(c.ReadOnly, own)
		if err := os.Symlink(filepath.Join(own, "packages"), filepath.Join(data, "packages")); err != nil {
			return nil, err
		}
		for _, index := range []string{"package_index.json", "library_index.json"} {
			if b, err := safepath.ReadRegular(filepath.Join(own, index), 256<<20); err == nil {
				if err := os.WriteFile(filepath.Join(data, index), b, 0o600); err != nil {
					return nil, err
				}
			}
		}
	}
	vendor, _, _ := strings.Cut(fqbn, ":")
	_, installed := os.Stat(filepath.Join(own, "packages", vendor, "hardware"))
	if _, err := os.Stat(systemCore); err == nil && installed != nil && vendor == "arduino" {
		if err := os.Symlink(systemCore, filepath.Join(user, "hardware", "arduino")); err != nil {
			return nil, err
		}
		if _, err := env.Tool("avr-gcc"); err != nil {
			return nil, err
		}
		// The CLI looks for its own copy of ctags; the distribution has one.
		if ctags, err := exec.LookPath("arduino-ctags"); err == nil {
			bin := filepath.Join(env.Work, ".tmp", "bin")
			if err := os.Symlink(ctags, filepath.Join(bin, "ctags")); err != nil {
				return nil, err
			}
			args = append(args, "--build-property", "runtime.tools.ctags.path="+bin)
		}
	}
	c.Args = append(args, "./"+src)

	var out strings.Builder
	log := env.Log
	env.Log = nil // the answer is one large JSON document
	exit, err := programming.Run(ctx, env, t, c, func(l string) { out.WriteString(l + "\n") })
	env.Log = log
	if err != nil {
		return nil, err
	}
	var ans struct {
		Out     string `json:"compiler_out"`
		Err     string `json:"compiler_err"`
		Error   string `json:"error"`
		Success bool   `json:"success"`
		Result  struct {
			Sections []struct {
				Name string  `json:"name"`
				Size float64 `json:"size"`
				Max  float64 `json:"max_size"`
			} `json:"executable_sections_size"`
			Platform struct {
				ID      string `json:"id"`
				Version string `json:"version"`
			} `json:"build_platform"`
		} `json:"builder_result"`
	}
	text := out.String()
	if i := strings.IndexByte(text, '{'); i < 0 || json.NewDecoder(strings.NewReader(text[i:])).Decode(&ans) != nil {
		if exit != nil {
			exit.Tail = tail(text)
			return nil, exit
		}
		return nil, errors.New("Arduino CLI gave no readable answer")
	}
	r := &op.Result{}
	scan := programming.Scanner(env, src, &r.Diagnostics)
	for _, l := range strings.Split(ans.Out+ans.Err, "\n") {
		scan(l)
		if log != nil && l != "" {
			fmt.Fprintln(log, l)
		}
	}
	_, warns := programming.Count(r.Diagnostics)
	r.Set("warnings", op.M(float64(warns), "", "Compiler warnings"))
	if !ans.Success {
		if errs, _ := programming.Count(r.Diagnostics); errs > 0 {
			return r, programming.Failure(r.Diagnostics, exit)
		}
		if strings.Contains(ans.Error, "not found") || strings.Contains(ans.Error, "not installed") {
			core := strings.Join(strings.SplitN(fqbn, ":", 3)[:2], ":")
			return r, &tools.MissingError{ID: "arduino-core", Name: "The Arduino core " + core, Reason: firstLine(ans.Error),
				Hint: "Install it yourself with: arduino-cli core install " + core + " (Ubuntu/Debian for arduino:avr: arduino-core-avr arduino-ctags)"}
		}
		return r, errors.New(firstLine(ans.Error))
	}
	if ans.Result.Platform.ID != "" {
		env.Logf("core %s %s", ans.Result.Platform.ID, ans.Result.Platform.Version)
		r.Assumptions = append(r.Assumptions, "Built with the installed core "+ans.Result.Platform.ID+" "+ans.Result.Platform.Version+".")
	}
	for _, s := range ans.Result.Sections {
		name := map[string]string{"text": "flash", "data": "ram"}[s.Name]
		if name == "" {
			continue
		}
		r.Set(name+"_used", op.M(s.Size, "B", "Used "+name))
		if s.Max > 0 {
			r.Set(name+"_percent", op.M(100*s.Size/s.Max, "%", "Share of the "+name+" available to sketches"))
		}
	}
	return r, nil
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1500 {
		return s[len(s)-1500:]
	}
	return s
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
