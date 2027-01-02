package packs

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

var testPrefix = "/pack-prefix" + strings.Repeat("_", 180)

type file struct {
	entry
	data string
}

func f(path, data string) file { return file{entry{Path: path}, data} }

// makePack writes a pack file and returns what Crimson would know about it.
func makePack(t *testing.T, dir, name, version string, change func(*Manifest, *[]file), files ...file) Known {
	t.Helper()
	m := &Manifest{Format: format, Name: name, Version: version, Title: name, Arch: "linux-amd64", Prefix: testPrefix, Tools: map[string]Program{}, Requires: []string{}}
	if name == "core" {
		m.Modules = []string{"numpy"}
		m.Tools["tool"] = Program{Path: "bin/tool", Version: version, Env: []string{"ROOT={pack}"}, Check: []string{"try"}}
	}
	for i := range files {
		if e := &files[i].entry; e.Link == "" {
			sum := sha256.Sum256([]byte(files[i].data))
			e.Hash, e.Size = hex.EncodeToString(sum[:]), int64(len(files[i].data))
			if strings.HasPrefix(e.Path, "bin/") {
				e.Exec = 1
			}
			m.Size += e.Size
		}
	}
	if change != nil {
		change(m, &files)
	}
	for _, x := range files {
		m.Files = append(m.Files, x.entry)
	}
	text, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	z, _ := zstd.NewWriter(&b)
	w := tar.NewWriter(z)
	put := func(name, data string) {
		if err := w.WriteHeader(&tar.Header{Name: name, Size: int64(len(data)), Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(data))
	}
	put("manifest.json", string(text))
	for _, x := range files {
		if x.Link == "" && x.Same == "" {
			put(x.Path, x.data)
		}
	}
	_, _ = w.Close(), z.Close()
	id := sha256.Sum256(text)
	k := Known{Name: name, File: name + "-" + version + ".pack", ID: hex.EncodeToString(id[:]), Version: version, Title: name, Packed: int64(b.Len()), Unpacked: m.Size, Requires: m.Requires, Tools: []string{"tool"}}
	if err := os.WriteFile(filepath.Join(dir, k.File), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return k
}

const script = "#!/bin/sh\necho ok\n"

func store(t *testing.T, ks ...Known) *Store {
	t.Helper()
	t.Setenv("CRIMSON_PACKS", filepath.Join(t.TempDir(), "packs"))
	s := Open()
	s.Sources, s.known = nil, map[string]Known{}
	for _, k := range ks {
		s.known[k.Name] = k
	}
	return s
}

func install(s *Store, from string, names ...string) error {
	_, err := s.Install(context.Background(), names, Options{From: from})
	return err
}

// leftovers lists what is in the folder besides packs.
func leftovers(s *Store) []string {
	var out []string
	l, _ := os.ReadDir(s.Dir)
	for _, e := range l {
		if e.Name() != ".lock" && e.Name() != "active.json" {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestInstallUpgradeRemove(t *testing.T) {
	dir := t.TempDir()
	program := "\x7fELF\x00" + testPrefix + "/lib:" + testPrefix + "/share\x00next\x00" + testPrefix + "\x00end"
	conf := "path = " + testPrefix + "/etc\n"
	octave := "# length: 197\n" + testPrefix + "/pkg\n"
	core := func(v string) Known {
		return makePack(t, dir, "core", v, func(m *Manifest, fs *[]file) {
			for i := range *fs {
				switch e := &(*fs)[i].entry; e.Path {
				case "lib/prog":
					e.Reloc = "bin"
				case "etc/conf":
					e.Reloc = "text"
				case "share/octave_packages":
					e.Reloc = "octave"
				}
			}
			twin := (*fs)[1]
			twin.Path, twin.Same = "lib/twin", "lib/data"
			*fs = append(*fs, twin, file{entry{Path: "bin/alias", Link: "tool"}, ""}, file{entry{Path: "lib/up", Link: "../etc"}, ""})
		}, f("bin/tool", script), f("lib/data", "data "+v), f("lib/prog", program), f("etc/conf", conf), f("share/octave_packages", octave))
	}
	one := core("1")
	extra := makePack(t, dir, "extra", "1", func(m *Manifest, fs *[]file) {
		m.Requires = []string{"core"}
		shared := f("lib/shared", "data 1")
		sum := sha256.Sum256([]byte(shared.data))
		shared.Size, shared.Hash, shared.From, shared.Same = 6, hex.EncodeToString(sum[:]), "core", "lib/data"
		*fs = append(*fs, shared)
	}, f("lib/own", "own"))
	s := store(t, one, extra)
	if err := install(s, dir, "extra"); err != nil {
		t.Fatal(err)
	}
	path, version, env, ok := s.Tool("tool")
	home := filepath.Dir(filepath.Dir(path))
	if !ok || version != "1" || len(env) != 1 || env[0] != "ROOT="+home {
		t.Fatal(path, version, env, ok)
	}
	if out, err := exec.Command(filepath.Join(home, "bin/alias")).Output(); err != nil || string(out) != "ok\n" {
		t.Errorf("%q %v", out, err)
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(home, p)); return string(b) }
	got := read("lib/prog")
	if len(got) != len(program) || !strings.HasPrefix(got, "\x7fELF\x00"+home+"/lib:"+home+"/share\x00") || !strings.Contains(got, "\x00next\x00"+home+"\x00") || !strings.HasSuffix(got, "\x00end") {
		t.Errorf("program: %q", got)
	}
	if got := read("lib/up/conf"); got != "path = "+home+"/etc\n" {
		t.Errorf("text: %q", got)
	}
	head, body, _ := strings.Cut(read("share/octave_packages"), "\n")
	if want := len(strings.TrimSuffix(body, "\n")) + 197 - len(testPrefix+"/pkg"); head != "# length: "+strings.TrimSpace(itoa(want)) {
		t.Errorf("octave: %s for a path of %d", head, len(body)-1)
	}
	if p, v, ok := s.Python([]string{"numpy"}); ok {
		t.Error("there is no Python here:", p, v)
	}
	a, _ := os.Stat(filepath.Join(home, "lib/data"))
	for _, same := range []string{filepath.Join(home, "lib/twin"), filepath.Join(s.active("extra").Dir, "lib/shared")} {
		if b, err := os.Stat(same); err != nil || !os.SameFile(a, b) {
			t.Errorf("%s does not share its file: %v", same, err)
		}
	}
	if r, err := s.Verify(context.Background(), "core"); err != nil || !r.OK || r.Files != 8 {
		t.Errorf("%+v %v", r, err)
	}
	// Nothing to do the second time.
	if r, _ := s.Install(context.Background(), []string{"core"}, Options{From: dir}); len(r.Installed) != 0 || len(r.Unchanged) != 1 {
		t.Errorf("%+v", r)
	}

	// A changed file is found and repaired, and never passed on to other packs.
	_ = os.Remove(filepath.Join(home, "lib/data"))
	if err := os.WriteFile(filepath.Join(home, "lib/data"), []byte("DATA 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Verify(context.Background(), "core"); r.OK || len(r.Changed) != 1 || r.Changed[0] != "lib/data" {
		t.Errorf("%+v", r)
	}
	if _, err := s.Install(context.Background(), []string{"extra"}, Options{From: dir, Repair: true}); err == nil || !strings.Contains(err.Error(), "repair that pack first") {
		t.Error(err)
	}
	if _, err := s.Install(context.Background(), []string{"core"}, Options{From: dir, Repair: true}); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Verify(context.Background(), "core"); !r.OK {
		t.Errorf("%+v", r)
	}

	// The next version is used only once it works; the old one stays until then.
	broken := makePack(t, dir, "core", "2", nil, f("bin/tool", "#!/bin/sh\necho no such library >&2; exit 127\n"))
	s.known["core"] = broken
	if err := install(s, dir, "core"); err == nil || !strings.Contains(err.Error(), "no such library") {
		t.Error(err)
	}
	if _, v, _, _ := s.Tool("tool"); v != "1" || len(leftovers(s)) != 2 {
		t.Error("the working version was lost:", v, leftovers(s))
	}
	s.known["core"] = core("3")
	if st := s.Statuses(); st[0].State != StateOutdated {
		t.Errorf("%+v", st[0])
	}
	if err := install(s, dir, "core"); err != nil {
		t.Fatal(err)
	}
	if _, v, _, _ := s.Tool("tool"); v != "3" {
		t.Error(v)
	}
	if _, err := s.Remove("core", ""); err == nil || !strings.Contains(err.Error(), "remove extra first") {
		t.Error(err)
	}
	if gone, err := s.Prune(); err != nil || len(gone) != 1 {
		t.Error(gone, err, leftovers(s), s.Statuses()[0])
	}
	for _, n := range []string{"extra", "core"} {
		if _, err := s.Remove(n, ""); err != nil {
			t.Error(err)
		}
	}
	if l := leftovers(s); len(l) != 0 {
		t.Error("left:", l)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestHostilePacks(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	link := func(p, to string) func(*Manifest, *[]file) {
		return func(m *Manifest, fs *[]file) { *fs = append([]file{{entry{Path: p, Link: to}, ""}}, *fs...) }
	}
	cases := map[string]struct {
		change func(*Manifest, *[]file)
		files  []file
		want   string
	}{
		"parent folder":       {nil, []file{f("../escape", "x")}, "unacceptable name"},
		"absolute path":       {nil, []file{f("/tmp/escape", "x")}, "unacceptable name"},
		"unclean path":        {nil, []file{f("a/../../escape", "x")}, "unacceptable name"},
		"its own record":      {nil, []file{f("pack.json", "x")}, "unacceptable name"},
		"twice the same":      {nil, []file{f("a", "x"), f("a", "y")}, "unacceptable name"},
		"absolute link":       {link("l", outside), nil, "leads out"},
		"link upwards":        {link("d/l", "../../x"), nil, "leads out"},
		"file through a link": {link("l", "d"), []file{f("d/x", "x"), f("l/y", "y")}, "inside a link"},
		"link to nowhere":     {link("l", "missing"), nil, "leads nowhere"},
		"link out of a link": {func(m *Manifest, fs *[]file) { // a/b is c, so a/b/../../.. is above the pack
			*fs = append(*fs, file{entry{Path: "a/b", Link: "../c"}, ""}, file{entry{Path: "a/z", Link: "b/../../outside"}, ""})
		}, []file{f("c/x", "x")}, "the link a/z"},
		"same outside": {func(m *Manifest, fs *[]file) {
			x := f("y", "x")
			x.From, x.Same = "core", "../../../etc/passwd"
			*fs = append(*fs, x)
		}, nil, "needs the core pack"},
		"wrong hash":     {func(m *Manifest, fs *[]file) { (*fs)[0].Hash = strings.Repeat("0", 64) }, []file{f("x", "x")}, "does not match its hash"},
		"wrong size":     {func(m *Manifest, fs *[]file) { (*fs)[0].Size = 9 }, []file{f("x", "x")}, "damaged"},
		"not listed":     {func(m *Manifest, fs *[]file) { m.Files = nil }, []file{f("x", "x")}, ""},
		"other computer": {func(m *Manifest, fs *[]file) { m.Arch = "linux-riscv64" }, []file{f("x", "x")}, "for linux-riscv64"},
		"newer glibc":    {func(m *Manifest, fs *[]file) { m.Glibc = "2.999" }, []file{f("x", "x")}, "glibc 2.999"},
		"too large":      {func(m *Manifest, fs *[]file) { m.Size = 1 << 60 }, []file{f("x", "x")}, "is free"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			k := makePack(t, dir, "evil", "1", c.change, append([]file{f("first", "1")}, c.files...)...)
			if c.want == "does not match its hash" || c.want == "damaged" {
				k = makePack(t, dir, "evil", "1", c.change, c.files...)
			}
			s := store(t, k)
			err := install(s, dir, "evil")
			if c.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("want %q, got %v", c.want, err)
			}
			if l := leftovers(s); len(l) != 0 {
				t.Error("left:", l)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(s.Dir), "escape")); err == nil {
				t.Error("a file was written outside")
			}
		})
	}
}

func TestDamagedFiles(t *testing.T) {
	dir := t.TempDir()
	k := makePack(t, dir, "core", "1", nil, f("bin/tool", script), f("lib/x", strings.Repeat("abcdefghij", 50_000)))
	path := filepath.Join(dir, k.File)
	good, _ := os.ReadFile(path)
	try := func(what, want string, b []byte) {
		t.Helper()
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		s := store(t, k)
		if err := install(s, dir, "core"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", what, err)
		}
		if l := leftovers(s); len(l) != 0 {
			t.Errorf("%s left %v", what, l)
		}
	}
	try("half a file", "incomplete", good[:len(good)/2])
	try("an empty file", "incomplete", nil)
	try("text", "damaged", []byte("<html>404 not found, and some more text</html>"))
	flipped := bytes.Clone(good)
	flipped[len(flipped)-20] ^= 0xff
	try("a changed byte", "Copy it again", flipped)
	// Another pack under the right name: its programs must never run.
	other := t.TempDir()
	makePack(t, other, "core", "1", nil, f("bin/tool", "#!/bin/sh\ntouch /tmp/ran\n"))
	foreign, _ := os.ReadFile(filepath.Join(other, k.File))
	try("a foreign pack", "not the pack that this Crimson was built with", foreign)

	_ = os.Remove(path)
	s := store(t, k)
	var gone *NotHereError
	if err := install(s, dir, "core"); !errors.As(err, &gone) {
		t.Error(err)
	}
	if err := install(s, dir, "cores"); err == nil || !strings.Contains(err.Error(), "knows core") {
		t.Error(err)
	}
}

func TestUnusableFolders(t *testing.T) {
	dir := t.TempDir()
	k := makePack(t, dir, "core", "1", nil, f("bin/tool", script))
	s := store(t, k)
	s.Dir = filepath.Join(t.TempDir(), "with a space")
	if err := install(s, dir, "core"); err == nil || !strings.Contains(err.Error(), "space") {
		t.Error(err)
	}
	s.Dir = filepath.Join(t.TempDir(), strings.Repeat("long", 50))
	if err := install(s, dir, "core"); err == nil || !strings.Contains(err.Error(), "shorter path") {
		t.Error(err)
	}
	s.Dir = "/proc/crimson-packs" // a folder that not even root can make
	if err := install(s, dir, "core"); err == nil || !strings.Contains(err.Error(), "CRIMSON_PACKS") {
		t.Error(err)
	}
}

// Two stores stand for two processes: the lock is on the folder.
func TestTwoAtOnceAndAfterACrash(t *testing.T) {
	dir := t.TempDir()
	k := makePack(t, dir, "core", "1", nil, f("bin/tool", script), f("lib/x", strings.Repeat("0123456789", 200_000)))
	s := store(t, k)
	// What a crash leaves: half a folder, and a whole one that was never tried.
	if err := os.MkdirAll(filepath.Join(s.Dir, ".new-core-1", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := install(s, dir, "core"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.activeFile()); err != nil {
		t.Fatal(err)
	}
	s.forget()
	if _, _, _, ok := s.Tool("tool"); ok {
		t.Error("a pack that was not tried is in use")
	}
	var wg sync.WaitGroup
	did := make([]*Result, 4)
	for i := range did {
		wg.Go(func() {
			o := &Store{Dir: s.Dir, known: s.known, progress: map[string]*Step{}, problem: map[string]string{}}
			r, err := o.Install(context.Background(), []string{"core"}, Options{From: dir})
			if err != nil {
				t.Error(err)
			}
			did[i] = r
		})
	}
	wg.Wait()
	n := 0
	for _, r := range did {
		n += len(r.Installed)
	}
	if n != 1 || len(leftovers(s)) != 1 {
		t.Error("installed", n, "times;", leftovers(s))
	}
}

func TestCancel(t *testing.T) {
	dir := t.TempDir()
	k := makePack(t, dir, "core", "1", nil, f("bin/tool", script))
	s := store(t, k)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Install(ctx, []string{"core"}, Options{From: dir}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if st := s.Statuses(); st[0].Progress != nil || st[0].Problem != "" || len(leftovers(s)) != 0 {
		t.Errorf("%+v %v", st[0], leftovers(s))
	}
}

func TestKnownPacks(t *testing.T) {
	s := Open()
	if names := s.Names(); len(names) == 0 || names[0] != "core" {
		t.Error(names)
	}
	for n, k := range s.known {
		if len(k.ID) != 64 || k.File == "" || k.Title == "" || k.Packed <= 0 {
			t.Errorf("%s: %+v", n, k)
		}
	}
}
