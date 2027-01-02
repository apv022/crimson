package packs

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/apv022/crimson/internal/jsonx"
)

const (
	infoFile  = "pack.json"  // the manifest without its files
	filesFile = "files.json" // the files as they were written
	maxFile   = 1 << 30
)

// Options of an installation.
type Options struct {
	From   string     // a folder with pack files; "" means beside the program
	Repair bool       // unpack again although this version is installed
	Report func(Step) // may be nil
}

// Result says what an installation did.
type Result struct {
	Installed []string `json:"installed"`
	Unchanged []string `json:"unchanged,omitempty"`
}

// Install unpacks packs, and first the packs that they need. Each one appears
// whole or not at all: it is unpacked beside the others under a hidden name,
// checked file by file, renamed, and used only after its programs started.
func (s *Store) Install(ctx context.Context, names []string, o Options) (*Result, error) {
	var all []string
	for _, n := range names {
		if _, ok := s.known[n]; !ok {
			return nil, s.unknown(n)
		}
		for _, x := range s.Names() {
			if x == n || s.needs(n, x) {
				all = append(all, x)
			}
		}
	}
	res := &Result{Installed: []string{}}
	for i, n := range all {
		if slices.Contains(all[:i], n) {
			continue
		}
		did, err := s.install(ctx, s.known[n], o, slices.Contains(names, n))
		s.mu.Lock()
		delete(s.progress, n)
		delete(s.problem, n)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.problem[n] = err.Error()
		}
		s.mu.Unlock()
		if err != nil {
			return res, err
		}
		if did {
			res.Installed = append(res.Installed, n)
		} else {
			res.Unchanged = append(res.Unchanged, n)
		}
	}
	return res, nil
}

func (s *Store) needs(a, b string) bool {
	return slices.ContainsFunc(s.known[a].Requires, func(r string) bool { return r == b || s.needs(r, b) })
}

// Pending lists the packs whose files are here and that are not in use yet.
func (s *Store) Pending() []string {
	var out []string
	for _, st := range s.Statuses() {
		if st.File != "" && (st.State == StateAvailable || st.State == StateOutdated) {
			out = append(out, st.Name)
		}
	}
	return out
}

func (s *Store) step(o Options, name, phase string, done float64) {
	st := Step{Pack: name, Phase: phase, Done: done}
	s.mu.Lock()
	s.progress[name] = &st
	s.mu.Unlock()
	if o.Report != nil {
		o.Report(st)
	}
}

func (s *Store) install(ctx context.Context, k Known, o Options, named bool) (bool, error) {
	repair := o.Repair && named
	if s.Dir == "" {
		return false, errors.New("there is no home folder to keep packs in; set CRIMSON_PACKS to a folder")
	}
	final := filepath.Join(s.Dir, k.folder())
	current := func() bool {
		p := s.active(k.Name)
		return p != nil && p.ID == k.ID && !repair
	}
	if current() {
		return false, nil
	}
	s.step(o, k.Name, "waiting", 0)
	if err := s.writable(); err != nil {
		return false, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()
	s.forget()
	if current() { // another Crimson did it meanwhile
		return false, nil
	}
	s.sweep()
	// One that was unpacked before a crash only has to prove itself again.
	info := Installed{}
	if repair || jsonx.ReadFile(filepath.Join(final, infoFile), &info) != nil || info.ID != k.ID {
		if err := s.unpack(ctx, k, o, final); err != nil {
			return false, fmt.Errorf("the %s pack was not installed: %w", k.Name, err)
		}
	}
	s.step(o, k.Name, "testing", 0.97)
	if err := tryPrograms(ctx, final); err != nil {
		if p := s.active(k.Name); p == nil || p.Dir != final {
			_ = s.discard(final)
		}
		return false, fmt.Errorf("the %s pack does not work on this computer: %w", k.Name, err)
	}
	return true, s.activate(k.Name, k.folder())
}

// writable makes the folder for packs and says plainly when it cannot be used.
func (s *Store) writable() error {
	if !safeDir.MatchString(s.Dir) {
		return fmt.Errorf("solvers cannot run from %q, because of a space or another special character in the path; set CRIMSON_PACKS to another folder", s.Dir)
	}
	err := os.MkdirAll(s.Dir, 0o755)
	if err == nil {
		var f *os.File
		if f, err = os.CreateTemp(s.Dir, ".try-*"); err == nil {
			f.Close()
			err = os.Remove(f.Name())
		}
	}
	if err != nil {
		return fmt.Errorf("packs cannot be kept in %s (%w); set CRIMSON_PACKS to a folder that you can write to", s.Dir, errors.Unwrap(err))
	}
	return nil
}

// lock keeps other Crimson processes from changing the folder. The system
// releases it when this process ends, however it ends.
func (s *Store) lock(ctx context.Context) (func(), error) {
	f, err := os.OpenFile(filepath.Join(s.Dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, err
		}
		if ctx == nil {
			f.Close()
			return nil, errors.New("another Crimson is installing packs; try again when it has finished")
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, context.Cause(ctx)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// sweep deletes what an interrupted installation left. The caller has the lock.
func (s *Store) sweep() {
	left, _ := filepath.Glob(filepath.Join(s.Dir, ".new-*"))
	old, _ := filepath.Glob(filepath.Join(s.Dir, ".old-*"))
	for _, p := range append(left, old...) {
		_ = os.RemoveAll(p)
	}
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// unpack writes the whole pack to a hidden folder and renames it to final.
func (s *Store) unpack(ctx context.Context, k Known, o Options, final string) (err error) {
	file, err := s.find(k, o.From)
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	src := &counter{r: f}
	z, err := zstd.NewReader(src, zstd.WithDecoderMaxWindow(1<<27), zstd.WithDecoderConcurrency(0))
	if err != nil {
		return err
	}
	defer z.Close()
	t := tar.NewReader(z)
	m, err := readManifest(t, k, filepath.Base(file))
	if err != nil {
		return err
	}
	if err := suits(m, final, s.Dir); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(s.Dir, ".new-"+k.Name+"-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(tmp)
			if errors.Is(err, syscall.ENOSPC) {
				err = fmt.Errorf("the disk became full; %s is needed", size(m.Size))
			}
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	// Names cannot lead out of a Root, whatever links are on the way.
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer root.Close()
	w := &writer{m: m, root: root, to: final, tmp: tmp, done: map[string]bool{}}
	total := k.Packed
	if st, err := f.Stat(); err == nil {
		total = st.Size()
	}
	report := func() { s.step(o, k.Name, "unpacking", 0.95*float64(src.n)/float64(max(total, 1))) }
	if err := w.contents(ctx, t, report); err != nil {
		return err
	}
	if err := w.repeated(ctx, s, k); err != nil {
		return err
	}
	files := m.Files
	m.Files = nil
	if err := jsonx.WriteFile(filepath.Join(tmp, filesFile), files, 0o644); err != nil {
		return err
	}
	if err := jsonx.WriteFile(filepath.Join(tmp, infoFile), Installed{Manifest: *m, ID: k.ID}, 0o644); err != nil {
		return err
	}
	s.step(o, k.Name, "saving", 0.95)
	if err := flush(tmp); err != nil { // a power cut after the rename must not leave empty files
		return err
	}
	if _, err := os.Lstat(final); err == nil {
		if err := s.discard(final); err != nil {
			return err
		}
	}
	return os.Rename(tmp, final)
}

func damaged(file string, err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return fmt.Errorf("%s is incomplete: it ends too early. Copy it again", file)
	}
	var system *fs.PathError
	if errors.As(err, &system) {
		return err
	}
	return fmt.Errorf("%s is damaged (%v). Copy it again", file, err)
}

func readManifest(t *tar.Reader, k Known, file string) (*Manifest, error) {
	h, err := t.Next()
	if err != nil {
		return nil, damaged(file, err)
	}
	if h.Name != "manifest.json" || h.Size > jsonx.MaxRecord {
		return nil, fmt.Errorf("%s is not a Crimson pack", file)
	}
	b, err := io.ReadAll(t)
	if err != nil {
		return nil, damaged(file, err)
	}
	m := &Manifest{}
	if err := json.Unmarshal(b, m); err != nil || m.Format != format {
		return nil, fmt.Errorf("%s is not a Crimson pack of this kind", file)
	}
	if id := sha256.Sum256(b); hex.EncodeToString(id[:]) != k.ID {
		return nil, fmt.Errorf("%s (%s %s) is not the pack that this Crimson was built with, so its programs are not trusted. Use the packs of the same download", file, m.Name, m.Version)
	}
	return m, checkManifest(m)
}

// checkManifest refuses names that lead out of the pack. The hash already
// vouches for the manifest; this is for the day that it does not.
func checkManifest(m *Manifest) error {
	if m.Prefix == "" || !safeDir.MatchString(m.Prefix) {
		return errors.New("the pack names no folder to replace")
	}
	links := map[string]bool{}
	seen := map[string]bool{infoFile: true, filesFile: true}
	for _, e := range m.Files {
		if !filepath.IsLocal(e.Path) || path.Clean(e.Path) != e.Path || strings.ContainsAny(e.Path, "\x00\n\\") || seen[e.Path] || e.Size < 0 || e.Size > maxFile {
			return fmt.Errorf("the pack lists a file with an unacceptable name or size: %.200q", e.Path)
		}
		seen[e.Path] = true
		if e.Link != "" {
			links[e.Path] = true
			if path.IsAbs(e.Link) || !filepath.IsLocal(path.Join(path.Dir(e.Path), e.Link)) {
				return fmt.Errorf("the link %.200q leads out of the pack", e.Path)
			}
		}
	}
	for _, e := range m.Files {
		for d := path.Dir(e.Path); d != "."; d = path.Dir(d) {
			if links[d] {
				return fmt.Errorf("the pack puts %.200q inside a link", e.Path)
			}
		}
	}
	return nil
}

// suits checks the computer before anything is written.
func suits(m *Manifest, final, dir string) error {
	if err := host(m); err != nil {
		return &UnsuitableError{err}
	}
	if len(final) > len(m.Prefix) {
		return fmt.Errorf("the path %s is %d characters long and can have %d; set CRIMSON_PACKS to a folder with a shorter path", final, len(final), len(m.Prefix))
	}
	if free, ok := freeSpace(dir); ok && free < m.Size+m.Size/20+64<<20 {
		return fmt.Errorf("it needs %s in %s, where %s is free", size(m.Size+m.Size/20+64<<20), dir, size(free))
	}
	return nil
}

// UnsuitableError says that a pack's programs cannot run on this computer, so
// that the other packs can still be installed.
type UnsuitableError struct{ Err error }

func (e *UnsuitableError) Error() string { return e.Err.Error() }
func (e *UnsuitableError) Unwrap() error { return e.Err }

// Check finds what would stop an installation, without writing anything. The
// first result holds the packs that cannot run here; the error stops them all.
func (s *Store) Check(names []string, from string) (map[string]error, error) {
	if s.Dir == "" || !safeDir.MatchString(s.Dir) {
		return nil, s.writable()
	}
	bad := map[string]error{}
	var need int64
	for _, n := range names {
		k, ok := s.known[n]
		if !ok {
			return nil, s.unknown(n)
		}
		if p := s.active(n); p != nil && p.ID == k.ID {
			continue
		}
		file, err := s.find(k, from)
		if err != nil {
			return nil, err
		}
		m, err := peek(file, k)
		if err != nil {
			return nil, err
		}
		if err := host(m); err != nil {
			bad[n] = err
			continue
		}
		if final := filepath.Join(s.Dir, k.folder()); len(final) > len(m.Prefix) {
			return nil, suits(m, final, s.Dir)
		}
		need += m.Size + m.Size/20
	}
	at := s.Dir
	for _, err := os.Stat(at); err != nil && at != "/"; _, err = os.Stat(at) {
		at = filepath.Dir(at)
	}
	if free, ok := freeSpace(at); ok && free < need+256<<20 {
		return bad, fmt.Errorf("the packs need %s in %s, where %s is free; choose some with --only, or set CRIMSON_PACKS to a folder on another disk", size(need+256<<20), s.Dir, size(free))
	}
	return bad, nil
}

func peek(file string, k Known) (*Manifest, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := zstd.NewReader(f, zstd.WithDecoderMaxWindow(1<<27), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return readManifest(tar.NewReader(z), k, filepath.Base(file))
}

func size(n int64) string {
	if n >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%d MB", (n+999_999)/1e6)
}

type writer struct {
	m    *Manifest
	root *os.Root
	tmp  string // where the files are written
	to   string // where they will be
	done map[string]bool
}

func (w *writer) mkdir(rel string) error {
	d := path.Dir(rel)
	if w.done[d] {
		return nil
	}
	w.done[d] = true
	return w.root.MkdirAll(d, 0o755)
}

func mode(e *entry) fs.FileMode {
	if e.Exec != 0 {
		return 0o755
	}
	return 0o644
}

// contents writes the files that the archive holds, and wants exactly those.
func (w *writer) contents(ctx context.Context, t *tar.Reader, report func()) error {
	want := map[string]*entry{}
	for i := range w.m.Files {
		if e := &w.m.Files[i]; e.Link == "" && e.Same == "" {
			want[e.Path] = e
		}
	}
	file := w.m.Name + "-" + w.m.Version + ".pack"
	last := time.Now()
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return damaged(file, err)
		}
		e := want[h.Name]
		if e == nil || h.Typeflag != tar.TypeReg || h.Size != e.Size {
			return fmt.Errorf("%s is damaged: it holds %.200q, which its list does not", file, h.Name)
		}
		delete(want, h.Name)
		if err := w.write(e, t, file); err != nil {
			return err
		}
		if time.Since(last) > 250*time.Millisecond {
			last = time.Now()
			report()
		}
	}
	for p := range want {
		return fmt.Errorf("%s is incomplete: %s is missing. Copy it again", file, p)
	}
	return nil
}

func (w *writer) write(e *entry, r io.Reader, file string) error {
	if err := w.mkdir(e.Path); err != nil {
		return err
	}
	f, err := w.root.OpenFile(e.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode(e))
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	read := &failing{r: io.TeeReader(r, sum)}
	if e.Reloc == "" {
		_, err = io.Copy(f, read)
	} else {
		var b []byte
		if b, err = io.ReadAll(read); err == nil {
			if b, err = relocate(b, e.Reloc, w.m.Prefix, w.to); err == nil {
				_, err = f.Write(b)
			}
		}
	}
	if read.err != nil {
		return damaged(file, read.err)
	}
	if err != nil {
		return err
	}
	if got := hexSum(sum); got != e.Hash {
		return fmt.Errorf("%s is damaged: %s does not match its hash. Copy it again", file, e.Path)
	}
	if e.Reloc != "" {
		if err := w.rehash(e); err != nil {
			return err
		}
	}
	return f.Close()
}

// failing remembers that reading failed, to tell a bad pack from a full disk.
type failing struct {
	r   io.Reader
	err error
}

func (f *failing) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil && err != io.EOF {
		f.err = err
	}
	return n, err
}

func hexSum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

func hashFile(name string) (string, int64, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hexSum(h), n, err
}

// rehash records a file as it is on this computer, for pack_verify.
func (w *writer) rehash(e *entry) error {
	h, n, err := hashFile(filepath.Join(w.tmp, filepath.FromSlash(e.Path)))
	e.Hash, e.Size = h, n
	return err
}

// repeated makes the files that are the same as another one, in this pack or
// in one it needs, as hard links where the disk can, and then the links.
func (w *writer) repeated(ctx context.Context, s *Store, k Known) error {
	for i := range w.m.Files {
		e := &w.m.Files[i]
		if e.Same == "" {
			continue
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err := w.mkdir(e.Path); err != nil {
			return err
		}
		to := filepath.Join(w.tmp, filepath.FromSlash(e.Path))
		if e.From == "" {
			if err := clone(filepath.Join(w.tmp, filepath.FromSlash(e.Same)), to, mode(e)); err != nil {
				return err
			}
			if e.Reloc != "" {
				if err := w.rehash(e); err != nil {
					return err
				}
			}
			continue
		}
		base := s.active(e.From)
		if base == nil || !filepath.IsLocal(e.Same) {
			return fmt.Errorf("it needs the %s pack, which is not installed", e.From)
		}
		from := filepath.Join(base.Dir, filepath.FromSlash(e.Same))
		if h, _, err := hashFile(from); err != nil || h != e.Hash {
			return fmt.Errorf("%s in the %s pack is missing or was changed; repair that pack first (pack_install with repair)", e.Same, e.From)
		}
		if err := clone(from, to, mode(e)); err != nil {
			return err
		}
	}
	for _, e := range w.m.Files {
		if e.Link == "" {
			continue
		}
		if err := w.mkdir(e.Path); err != nil {
			return err
		}
		if err := w.root.Symlink(e.Link, e.Path); err != nil {
			return err
		}
	}
	inside, err := filepath.EvalSymlinks(w.tmp)
	if err != nil {
		return err
	}
	for _, e := range w.m.Files {
		if e.Link == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(filepath.Join(w.tmp, filepath.FromSlash(e.Path)))
		if err != nil || !strings.HasPrefix(real, inside+"/") {
			return fmt.Errorf("the link %s in the pack leads nowhere or out of it", e.Path)
		}
	}
	return nil
}

// clone links to a file, or copies it when it has another mode or disk.
func clone(from, to string, m fs.FileMode) error {
	if st, err := os.Lstat(from); err != nil {
		return err
	} else if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", from)
	} else if st.Mode().Perm() == m && os.Link(from, to) == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, m)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// relocate puts the real folder where the build had a long stand-in. In a
// program the text that holds it keeps its length, filled up with zeros.
func relocate(b []byte, kind, prefix, dir string) ([]byte, error) {
	old, real := []byte(prefix), []byte(dir)
	switch kind {
	case "text":
		return bytes.ReplaceAll(b, old, real), nil
	case "octave": // a data file that gives the length of every text
		lines := bytes.Split(b, []byte("\n"))
		for i, l := range lines {
			if !bytes.Contains(l, old) {
				continue
			}
			lines[i] = bytes.ReplaceAll(l, old, real)
			var n int
			if i > 0 {
				if _, err := fmt.Sscanf(string(lines[i-1]), "# length: %d", &n); err == nil {
					lines[i-1] = fmt.Appendf(nil, "# length: %d", n+len(lines[i])-len(l))
				}
			}
		}
		return bytes.Join(lines, []byte("\n")), nil
	case "bin":
		if len(real) > len(old) {
			return nil, errors.New("the folder's path is too long")
		}
		b = slices.Clone(b)
		for at := 0; ; {
			i := bytes.Index(b[at:], old)
			if i < 0 {
				return b, nil
			}
			at += i
			end := at + max(bytes.IndexByte(b[at:], 0), 0)
			if end == at {
				end = len(b)
			}
			n := copy(b[at:end], bytes.ReplaceAll(b[at:end], old, real))
			clear(b[at+n : end])
			at = end
		}
	}
	return nil, fmt.Errorf("unknown kind of path %q", kind)
}

// tryPrograms starts every program of a pack once.
func tryPrograms(ctx context.Context, dir string) error {
	p := Installed{}
	if err := jsonx.ReadFile(filepath.Join(dir, infoFile), &p); err != nil {
		return err
	}
	ids := make([]string, 0, len(p.Tools))
	for id := range p.Tools {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	scratch, err := os.MkdirTemp("", "crimson-pack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	for _, id := range ids {
		t := p.Tools[id]
		if t.Check == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		prog := filepath.Join(dir, filepath.FromSlash(t.Path))
		cmd := exec.CommandContext(ctx, prog, t.Check...)
		cmd.Dir = scratch
		cmd.Env = []string{"PATH=" + filepath.Dir(prog) + ":/usr/bin:/bin", "HOME=" + scratch, "TMPDIR=" + scratch, "LC_ALL=C.UTF-8", "PYTHONDONTWRITEBYTECODE=1", "MPLBACKEND=Agg"}
		for _, e := range t.Env {
			cmd.Env = append(cmd.Env, strings.ReplaceAll(e, "{pack}", dir))
		}
		cmd.WaitDelay = 3 * time.Second
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil && (t.Says == "" || !strings.Contains(string(out), t.Says)) {
			said := strings.TrimSpace(string(out))
			if len(said) > 500 {
				said = said[len(said)-500:]
			}
			return fmt.Errorf("%s: %v %s", id, err, said)
		}
	}
	return nil
}

// Report is the result of checking an unpacked pack.
type Report struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Path    string   `json:"path"`
	OK      bool     `json:"ok"`
	Files   int      `json:"files"`
	Changed []string `json:"changed,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Problem string   `json:"problem,omitempty"`
	Seconds float64  `json:"seconds"`
}

// Verify compares every file of an unpacked pack with its hash and starts its
// programs.
func (s *Store) Verify(ctx context.Context, name string) (*Report, error) {
	p := s.active(name)
	if p == nil {
		return nil, s.unknown(name)
	}
	start := time.Now()
	r := &Report{Name: name, Version: p.Version, Path: p.Dir}
	var files []entry
	if err := jsonx.ReadFile(filepath.Join(p.Dir, filesFile), &files); err != nil {
		r.Problem = "the list of its files cannot be read: " + err.Error()
		return r, nil
	}
	const most = 20
	for _, e := range files {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		r.Files++
		f := filepath.Join(p.Dir, filepath.FromSlash(e.Path))
		if e.Link != "" {
			if l, err := os.Readlink(f); err != nil {
				r.Missing = append(r.Missing, e.Path)
			} else if l != e.Link {
				r.Changed = append(r.Changed, e.Path)
			}
			continue
		}
		if h, _, err := hashFile(f); err != nil {
			r.Missing = append(r.Missing, e.Path)
		} else if h != e.Hash {
			r.Changed = append(r.Changed, e.Path)
		}
	}
	if n := len(r.Changed) + len(r.Missing); n > 0 {
		r.Problem = fmt.Sprintf("%d files are missing or were changed; pack_install with repair writes them again", n)
		r.Changed, r.Missing = r.Changed[:min(len(r.Changed), most)], r.Missing[:min(len(r.Missing), most)]
	} else if err := tryPrograms(ctx, p.Dir); err != nil {
		r.Problem = err.Error()
	}
	r.OK = r.Problem == ""
	r.Seconds = float64(time.Since(start).Milliseconds()) / 1000
	return r, nil
}
