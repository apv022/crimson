package programming

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/crimson/internal/adapters/adaptertest"
	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/tools"
)

type params = map[string]any

func at(t *testing.T, d op.Diagnostic, file string, line int) {
	t.Helper()
	if d.File != file || d.Line != line || d.Severity != "error" {
		t.Errorf("%+v is not at %s:%d", d, file, line)
	}
}

func solvers(r *jobs.Record) string {
	var s []string
	for _, x := range r.Solvers {
		s = append(s, x.Name+" "+x.Version)
	}
	return strings.Join(s, ", ")
}

func TestEverythingNeedsApproval(t *testing.T) {
	n := 0
	for _, o := range op.All() {
		if s := o.Spec(); s.Domain == domain {
			n++
			if s.Risk != op.Code {
				t.Errorf("%s runs project code but has risk %q", s.ID, s.Risk)
			}
		}
	}
	if n < 9 {
		t.Fatal(n)
	}
}

func TestGo(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("go.build")
	b.Write("tool/go.mod", "module example.com/tool\n\ngo 1.21\n",
		"tool/cmd/hello/main.go", "package main\n\nimport \"example.com/tool/calc\"\n\nfunc main() { println(calc.Twice(21)) }\n",
		"tool/calc/calc.go", "// Package calc doubles.\npackage calc\n\n// Twice doubles x.\nfunc Twice(x int) int { return 2 * x }\n\n// Half is not covered by a test.\nfunc Half(x int) int { return x / 2 }\n",
		"tool/calc/calc_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) {\n\tif Twice(2) != 4 {\n\t\tt.Fatal(\"wrong\")\n\t}\n}\n\nfunc TestLater(t *testing.T) { t.Skip(\"not yet\") }\n")
	r := b.Run(jobs.Succeeded, "go.build", params{"dir": "tool"})
	if b.Metric(r, "outputs") != 1 || b.Metric(r, "errors") != 0 || !strings.HasPrefix(solvers(r), "Go 1.") {
		t.Fatalf("%+v %s", r.Metrics, solvers(r))
	}
	if head := b.Artifact(r, "out/hello"); !strings.HasPrefix(string(head), "\x7fELF") {
		t.Fatal("not a program")
	}
	for _, d := range []string{".home", ".tmp"} {
		if _, err := os.Stat(filepath.Join(b.Project.Root, "runs", r.ID, "work", d)); err == nil {
			t.Error("left", d)
		}
	}
	// Cross-compiling and a library without a program.
	r = b.Run(jobs.Succeeded, "go.build", params{"dir": "tool", "packages": "./cmd/hello", "goos": "windows", "goarch": "arm64"})
	if !strings.HasPrefix(string(b.Artifact(r, "out/hello.exe")), "MZ") {
		t.Fatal("not a Windows program")
	}
	r = b.Run(jobs.Succeeded, "go.build", params{"dir": "tool", "packages": "./calc"})
	if b.Metric(r, "outputs") != 0 {
		t.Fatal(r.Metrics)
	}

	r = b.Run(jobs.Succeeded, "go.test", params{"dir": "tool"})
	if b.Metric(r, "tests") != 2 || b.Metric(r, "tests_passed") != 1 || b.Metric(r, "tests_skipped") != 1 {
		t.Fatalf("%+v", r.Metrics)
	}
	// One of two statements in calc is covered; the command has no tests.
	if c := b.Metric(r, "coverage"); c != 50 && c != 25 {
		t.Fatal(c)
	}
	if log := b.Log(r); strings.Contains(log, `"Action"`) || !strings.Contains(log, "--- PASS: TestTwice") {
		t.Fatal(log)
	}

	b.Write("tool/calc/calc_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) {\n\tt.Run(\"three\", func(t *testing.T) {\n\t\tif got := Twice(3); got != 7 {\n\t\t\tt.Errorf(\"got %d, want 7\", got)\n\t\t}\n\t})\n}\n")
	r = b.Run(jobs.Failed, "go.test", params{"dir": "tool"})
	at(t, b.Diagnostic(r, "got 6, want 7"), "tool/calc/calc_test.go", 8)
	if b.Metric(r, "tests_failed") != 2 || !strings.Contains(r.Error.Message, "2 of 2 tests failed") {
		t.Fatalf("%+v %+v", r.Metrics, r.Error)
	}

	b.Write("tool/calc/calc.go", "package calc\n\nfunc Twice(x int) int {\n\tvar unused int\n\treturn 2 * y\n}\n")
	r = b.Run(jobs.Failed, "go.build", params{"dir": "tool"})
	at(t, b.Diagnostic(r, "undefined: y"), "tool/calc/calc.go", 5)
	at(t, b.Diagnostic(r, "declared and not used"), "tool/calc/calc.go", 4)
	if b.Metric(r, "errors") != 2 {
		t.Fatal(r.Metrics)
	}
	r = b.Run(jobs.Failed, "go.test", params{"dir": "tool"})
	at(t, b.Diagnostic(r, "undefined: y"), "tool/calc/calc.go", 5)
}

func TestC(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("cc.build")
	b.Write("app/sum.h", "double sum(int n);\n",
		"app/sum.c", "#include \"sum.h\"\ndouble sum(int n) { double s = 0; for (int i = 1; i <= n; i++) s += 1.0 / ((double)i * i); return s; }\n",
		"app/main.c", "#include <stdio.h>\n#include <stdlib.h>\n#include \"sum.h\"\nint main(int argc, char **argv) {\n  int n = argc > 1 ? atoi(argv[1]) : 10;\n  printf(\"terms: %d\\n@@metric basel %.9f\\n@@metric height 1.5 m\\n\", n, sum(n));\n  return 0;\n}\n")
	r := b.Run(jobs.Succeeded, "cc.build", params{"dir": "app", "name": "basel", "standard": "c11", "run": true, "args": []any{"100000"}})
	// The sum of 1/n^2 is pi^2/6; stopping at N leaves out about 1/N.
	if v := b.Metric(r, "basel"); v < 1.644924 || v > 1.644925 {
		t.Fatal(v)
	}
	if r.Metrics["height"].Unit != "m" || b.Metric(r, "exit_code") != 0 || !strings.Contains(b.View(r, "Program output").Text, "terms: 100000") {
		t.Fatalf("%+v", r.Metrics)
	}
	// Mixed C and C++, a warning, and a program that fails.
	b.Write("mix/c.c", "int three(void) { int unused; return 3; }\n",
		"mix/main.cpp", "extern \"C\" int three(void);\n#include <vector>\nint main() { return (int)std::vector<int>(three()).size(); }\n")
	r = b.Run(jobs.Failed, "cc.build", params{"dir": "mix", "standard": "c++17", "run": true})
	if b.Metric(r, "exit_code") != 3 || b.Metric(r, "warnings") != 1 || !strings.Contains(solvers(r), "C++") {
		t.Fatalf("%+v %s", r.Metrics, solvers(r))
	}
	// Errors in several files, then a linker error.
	b.Write("bad/a.c", "int a(void) {\n  return b;\n}\n", "bad/b.c", "#include \"nothing.h\"\n")
	r = b.Run(jobs.Failed, "cc.build", params{"dir": "bad"})
	at(t, b.Diagnostic(r, "undeclared"), "bad/a.c", 2)
	at(t, b.Diagnostic(r, "nothing.h: No such file"), "bad/b.c", 1)
	if !strings.Contains(r.Error.Message, "2 errors; the first is bad/a.c:2") {
		t.Fatal(r.Error.Message)
	}
	b.Write("link/a.c", "int missing(void);\nint main(void) { return missing(); }\n")
	r = b.Run(jobs.Failed, "cc.build", params{"dir": "link"})
	if d := b.Diagnostic(r, "undefined reference to `missing'"); d.File != "link/a.c" {
		t.Fatalf("%+v", d)
	}
	// The sanitizer finds what plain running does not.
	b.Write("oob/a.c", "#include <stdlib.h>\nint main(int argc, char **argv) {\n  (void)argv;\n  int *p = malloc(4 * sizeof *p);\n  int v = p[argc + 3];\n  free(p);\n  return v & 0;\n}\n")
	r = b.Run(jobs.Failed, "cc.build", params{"dir": "oob", "sanitize": true, "run": true})
	if log := b.Log(r); !strings.Contains(log, "heap-buffer-overflow") && !strings.Contains(log, "insufficient space") {
		t.Fatal(b.Log(r))
	}
}

func TestProgramsAreBounded(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("cc.build")
	b.Write("net/a.c", "#include <arpa/inet.h>\n#include <stdio.h>\n#include <sys/socket.h>\nint main(void) {\n  struct sockaddr_in a = {.sin_family = AF_INET, .sin_port = htons(53)};\n  a.sin_addr.s_addr = htonl(0x08080808);\n  int s = socket(AF_INET, SOCK_DGRAM, 0);\n  printf(\"@@metric connected %d\\n\", connect(s, (void *)&a, sizeof a) == 0);\n  FILE *f = fopen(\"../../../crimson.json\", \"r\");\n  printf(\"@@metric read_project %d\\n\", f != 0);\n  return 0;\n}\n")
	if how, err := b.Manager.Sandbox.Isolated(); err != nil || how != "bubblewrap" {
		t.Skip("no isolation here")
	}
	r := b.Run(jobs.Succeeded, "cc.build", params{"dir": "net", "run": true})
	if b.Metric(r, "connected") != 0 || b.Metric(r, "read_project") != 0 {
		t.Fatalf("%+v", r.Metrics)
	}
	b.Write("loop/a.c", "#include <stdio.h>\nint main(void) { puts(\"started\"); fflush(stdout); for (;;) ; }\n")
	run := b.Submit("cc.build", params{"dir": "loop", "run": true})
	for range 200 {
		if strings.Contains(b.Log(run), "started") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	began := time.Now()
	if err := b.Manager.Cancel(b.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	if r := b.Wait(run.ID); r.Status != jobs.Cancelled || time.Since(began) > 10*time.Second {
		t.Fatal(r.Status, time.Since(began))
	}
}

func TestMake(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("make.build")
	b.Need("cc.build")
	b.Write("m/Makefile", "CFLAGS = -O1 -Wall\nhi: hi.o\n\t$(CC) -o $@ $^\ntest: hi\n\t./hi\nclean:\n\trm -f hi hi.o\n", "m/hi.c", "#include <stdio.h>\nint main(void) { puts(\"hi \" WHO); return 0; }\n")
	r := b.Run(jobs.Succeeded, "make.build", params{"dir": "m", "target": "test", "variables": []any{`CPPFLAGS=-DWHO='"there"'`}})
	if b.Metric(r, "outputs") != 1 || !strings.Contains(b.Log(r), "hi there") {
		t.Fatal(r.Metrics, b.Log(r))
	}
	r = b.Run(jobs.Failed, "make.build", params{"dir": "m"})
	at(t, b.Diagnostic(r, "WHO"), "m/hi.c", 2)
	b.Write("m/Makefile", "all:\n\t@false\n")
	r = b.Run(jobs.Failed, "make.build", params{"dir": "m"})
	at(t, b.Diagnostic(r, "Error 1"), "m/Makefile", 2)
	b.Write("m/Makefile", "all:\n        spaces\n")
	r = b.Run(jobs.Failed, "make.build", params{"dir": "m"})
	at(t, b.Diagnostic(r, "missing separator"), "m/Makefile", 2)
	r = b.Run(jobs.Failed, "make.build", params{"dir": "m", "target": "--eval=x"})
	if !strings.Contains(r.Error.Message, "dash") {
		t.Fatal(r.Error)
	}
}

func TestCMake(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("cmake.build")
	b.Need("cc.build")
	lists := "cmake_minimum_required(VERSION 3.16)\nproject(demo C)\nadd_library(calc STATIC calc.c)\nadd_executable(check check.c)\ntarget_link_libraries(check calc)\nenable_testing()\nadd_test(NAME two COMMAND check 2 4)\nadd_test(NAME three COMMAND check 3 6)\n"
	b.Write("c/CMakeLists.txt", lists, "c/calc.c", "int twice(int x) { return 2 * x; }\n",
		"c/check.c", "#include <stdio.h>\n#include <stdlib.h>\nint twice(int);\nint main(int c, char **v) {\n  if (c < 3) return 2;\n  int got = twice(atoi(v[1]));\n  if (got != atoi(v[2])) { printf(\"got %d, want %s\\n\", got, v[2]); return 1; }\n  return 0;\n}\n")
	r := b.Run(jobs.Succeeded, "cmake.build", params{"dir": "c", "test": true})
	if b.Metric(r, "outputs") != 2 || b.Metric(r, "tests_passed") != 2 {
		t.Fatalf("%+v", r.Metrics)
	}
	b.Write("c/CMakeLists.txt", strings.Replace(lists, "3 6", "3 7", 1))
	r = b.Run(jobs.Failed, "cmake.build", params{"dir": "c", "test": true})
	if b.Metric(r, "tests_failed") != 1 || !strings.Contains(b.Diagnostic(r, "three").Message, "got 6, want 7") {
		t.Fatalf("%+v", r.Diagnostics)
	}
	b.Write("c/CMakeLists.txt", lists, "c/calc.c", "int twice(int x) {\n  return 2 * x\n}\n")
	r = b.Run(jobs.Failed, "cmake.build", params{"dir": "c"})
	at(t, b.Diagnostic(r, "expected ‘;’"), "c/calc.c", 2)
	b.Write("c/CMakeLists.txt", "cmake_minimum_required(VERSION 3.16)\nproject(demo C)\n\nmessage(FATAL_ERROR \"no luck\")\n")
	r = b.Run(jobs.Failed, "cmake.build", params{"dir": "c"})
	at(t, b.Diagnostic(r, "no luck"), "c/CMakeLists.txt", 4)
}

func TestPython(t *testing.T) {
	good := []string{"py/calc.py", "def half(x):\n    return x / 2\n",
		"py/test_calc.py", "import unittest\nimport calc\n\n\nclass T(unittest.TestCase):\n    def test_half(self):\n        self.assertEqual(calc.half(3), 1.5)\n\n    @unittest.skip('later')\n    def test_later(self):\n        pass\n"}
	bad := "import unittest\nimport calc\n\n\nclass T(unittest.TestCase):\n    def test_half(self):\n        self.assertEqual(calc.half(3), 1)\n\n    def test_ok(self):\n        pass\n\n    def test_type(self):\n        calc.half('a')\n"
	for _, runner := range []string{"unittest", "pytest"} {
		t.Run(runner, func(t *testing.T) {
			b := adaptertest.New(t)
			b.Need("python.test")
			if _, err := b.Manager.Tools.Python("pytest"); err != nil && runner == "pytest" {
				t.Skip(err)
			}
			b.Write(good...)
			p := params{"dir": "py", "runner": runner}
			r := b.Run(jobs.Succeeded, "python.test", p)
			if b.Metric(r, "tests_passed") != 1 || b.Metric(r, "tests_skipped") != 1 {
				t.Fatalf("%+v", r.Metrics)
			}
			b.Write("py/test_calc.py", bad)
			r = b.Run(jobs.Failed, "python.test", p)
			if b.Metric(r, "tests_failed") != 2 || b.Metric(r, "tests_passed") != 1 {
				t.Fatalf("%+v", r.Metrics)
			}
			at(t, b.Diagnostic(r, "1.5 != 1"), "py/test_calc.py", 7)
			at(t, b.Diagnostic(r, "TypeError"), "py/calc.py", 2)
			r = b.Run(jobs.Succeeded, "python.test", params{"dir": "py", "runner": runner, "select": "ok"})
			if b.Metric(r, "tests_passed") != 1 {
				t.Fatalf("%+v", r.Metrics)
			}
			b.Write("py/test_calc.py", "import nothing_here\n")
			r = b.Run(jobs.Failed, "python.test", p)
			b.Diagnostic(r, "nothing_here")
			b.Write("py/test_calc.py", "")
			r = b.Run(jobs.Failed, "python.test", p)
			if !strings.Contains(r.Error.Message, "no tests were found") {
				t.Fatal(r.Error)
			}
			b.Write("py/test_calc.py", "import os, unittest\n\n\nclass T(unittest.TestCase):\n    def test_a(self):\n        pass\n\n    def test_b(self):\n        os._exit(0)\n")
			b.Run(jobs.Failed, "python.test", p) // leaving early is not success
		})
	}
}

func TestRust(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("cargo.build")
	b.Write("rs/Cargo.toml", "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"rs/src/lib.rs", "/// Doubles x.\n///\n/// ```\n/// assert_eq!(demo::twice(2), 4);\n/// ```\npub fn twice(x: i32) -> i32 {\n    let y = 1;\n    2 * x\n}\n\n#[cfg(test)]\nmod tests {\n    #[test]\n    fn three() {\n        assert_eq!(super::twice(3), 6);\n    }\n\n    #[test]\n    #[ignore]\n    fn later() {}\n}\n",
		"rs/src/main.rs", "fn main() {\n    println!(\"{}\", demo::twice(21));\n}\n")
	r := b.Run(jobs.Succeeded, "cargo.build", params{"dir": "rs"})
	if b.Metric(r, "outputs") != 1 || b.Metric(r, "warnings") != 1 || !strings.HasPrefix(string(b.Artifact(r, "out/demo")), "\x7fELF") {
		t.Fatalf("%+v", r.Metrics)
	}
	if d := b.Diagnostic(r, "unused variable"); d.File != "rs/src/lib.rs" || d.Line != 7 || d.Severity != "warning" {
		t.Fatalf("%+v", d)
	}
	r = b.Run(jobs.Succeeded, "cargo.test", params{"dir": "rs"})
	if b.Metric(r, "tests_passed") != 2 || b.Metric(r, "tests_skipped") != 1 { // a unit test and a documentation test
		t.Fatalf("%+v\n%s", r.Metrics, b.Log(r))
	}
	b.Write("rs/src/lib.rs", "pub fn twice(x: i32) -> i32 {\n    2 * x\n}\n\n#[test]\nfn three() {\n    assert_eq!(twice(3), 7, \"doubling\");\n}\n")
	r = b.Run(jobs.Failed, "cargo.test", params{"dir": "rs"})
	at(t, b.Diagnostic(r, "doubling"), "rs/src/lib.rs", 7)
	b.Write("rs/src/lib.rs", "pub fn twice(x: i32) -> i32 {\n    2 * z\n}\n")
	r = b.Run(jobs.Failed, "cargo.build", params{"dir": "rs"})
	at(t, b.Diagnostic(r, "cannot find value `z`"), "rs/src/lib.rs", 2)
	b.Write("rs/Cargo.toml", "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n[dependencies]\nserde = \"1\"\n")
	r = b.Run(jobs.Failed, "cargo.build", params{"dir": "rs"})
	if !strings.Contains(r.Error.Message, "serde") {
		t.Fatal(r.Error.Message)
	}
}

func TestReproducible(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("cc.build")
	src := "#include <stdio.h>\nint main(void) { puts(__DATE__ \" \" __TIME__ \" \" __FILE__); return 0; }\n"
	b.Write("d/a.c", src)
	r := b.Run(jobs.Succeeded, "code.reproducible", params{"dir": "d"})
	if b.Metric(r, "reproducible") != 1 || b.Metric(r, "outputs") != 1 || !strings.Contains(string(b.Artifact(r, "reproducible.json")), `"GCC (C)"`) || r.Solvers[0].Version == "" {
		t.Fatalf("%+v %+v %v", r.Metrics, r.Solvers, r.Warnings)
	}
	// With the real time compiled in, the two builds differ.
	r = b.Run(jobs.Succeeded, "code.reproducible", params{"dir": "d", "fixed_date": false})
	if b.Metric(r, "reproducible") != 0 || len(r.Warnings) != 1 {
		t.Fatalf("%+v %v", r.Metrics, r.Warnings)
	}
	// A Makefile that compiles in its folder is caught only by moving it.
	b.Write("mk/Makefile", "p: a.c\n\t$(CC) -DWHERE='\"$(CURDIR)\"' -o p a.c\n", "mk/a.c", "#include <stdio.h>\nint main(void) { puts(WHERE); return 0; }\n")
	if b.Manager.Missing(mustSpec(t, "make.build")) == nil {
		if r = b.Run(jobs.Succeeded, "code.reproducible", params{"dir": "mk"}); b.Metric(r, "reproducible") != 0 {
			t.Fatal(r.Metrics)
		}
		if r = b.Run(jobs.Succeeded, "code.reproducible", params{"dir": "mk", "different_folder": false}); b.Metric(r, "reproducible") != 1 {
			t.Fatal(r.Warnings)
		}
	}
	b.Write("bad/a.c", "int main(void) { return x; }\n")
	r = b.Run(jobs.Failed, "code.reproducible", params{"dir": "bad"})
	at(t, b.Diagnostic(r, "undeclared"), "bad/a.c", 1)
}

func mustSpec(t *testing.T, id string) op.Spec {
	t.Helper()
	o, ok := op.Get(id)
	if !ok {
		t.Fatal(id)
	}
	return o.Spec()
}

func TestReproducibleEverySystem(t *testing.T) {
	for id, files := range map[string][]string{
		"go.build":    {"s/go.mod", "module example.com/s\n\ngo 1.21\n", "s/main.go", "package main\n\nimport \"runtime\"\n\nfunc main() { _, f, _, _ := runtime.Caller(0); println(f) }\n"},
		"cmake.build": {"s/CMakeLists.txt", "cmake_minimum_required(VERSION 3.16)\nproject(s C)\nadd_library(l STATIC l.c)\nadd_executable(p a.c)\ntarget_link_libraries(p l)\n", "s/l.c", "const char *where(void) { return __FILE__; }\n", "s/a.c", "#include <stdio.h>\nconst char *where(void);\nint main(void) { return puts(where()) < 0; }\n"},
		"cargo.build": {"s/Cargo.toml", "[package]\nname = \"s\"\nversion = \"0.1.0\"\nedition = \"2021\"\n", "s/src/main.rs", "fn main() {\n    println!(\"{}\", file!());\n    panic!(\"x\");\n}\n"},
	} {
		t.Run(id, func(t *testing.T) {
			b := adaptertest.New(t)
			b.Need(id)
			b.Write(files...)
			r := b.Run(jobs.Succeeded, "code.reproducible", params{"dir": "s"})
			if b.Metric(r, "reproducible") != 1 || b.Metric(r, "outputs") < 1 {
				t.Fatalf("%+v %v", r.Metrics, r.Warnings)
			}
		})
	}
}

func TestGoUsesDownloadedModules(t *testing.T) {
	b := adaptertest.New(t)
	b.Need("go.build")
	sums, err := os.ReadFile("../../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	const mod = "github.com/apv022/sol@v0.3.43" // the one Crimson itself uses
	if _, err := os.Stat(filepath.Join(tools.GoModCache(), filepath.FromSlash(mod))); err != nil {
		t.Skip(err)
	}
	b.Write("m/go.mod", "module example.com/m\n\ngo 1.27.5\n\nrequire github.com/apv022/sol v0.3.43\n", "m/go.sum", string(sums),
		"m/main.go", "package main\n\nimport \"github.com/apv022/sol/sdk/go/sol\"\n\nfunc main() { println(sol.ApprovalNever) }\n")
	b.Run(jobs.Succeeded, "go.build", params{"dir": "m"})
	b.Write("m/go.mod", "module example.com/m\n\ngo 1.21\n", "m/main.go", "package main\n\nimport _ \"example.com/absent\"\n\nfunc main() {}\n")
	r := b.Run(jobs.Failed, "go.build", params{"dir": "m"})
	at(t, b.Diagnostic(r, "example.com/absent"), "m/main.go", 3)
}
