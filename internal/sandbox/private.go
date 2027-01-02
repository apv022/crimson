package sandbox

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// within reports whether path is dir or something below it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// privateSystemFiles lists what in /etc other users cannot read but this
// process could, which matters when Crimson runs as root.
func privateSystemFiles() (files, dirs []string) {
	_ = filepath.WalkDir("/etc", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		switch {
		case d.IsDir() && p != "/etc" && info.Mode().Perm()&0o005 != 0o005:
			dirs = append(dirs, p)
			return fs.SkipDir
		case d.Type().IsRegular() && info.Mode().Perm()&0o004 == 0:
			files = append(files, p)
		}
		return nil
	})
	return files, dirs
}

// homeParts narrows a tool prefix that is, or holds, the user's home folder or
// ~/.local to the parts that hold programs, so that installing a tool there
// does not open keys, browsers' profiles and Crimson's own state to it.
func homeParts(prefix, program string) []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "/" || !filepath.IsAbs(home) {
		return []string{prefix}
	}
	homes := []string{home}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
		homes = append(homes, real)
	}
	for _, h := range homes {
		local := filepath.Join(h, ".local")
		if !within(h, prefix) && prefix != local {
			continue
		}
		if program == prefix { // a folder, not a program: never the whole home
			return nil
		}
		dir := filepath.Dir(program)
		if filepath.Base(dir) != "bin" { // ~/tool: nothing but the file itself
			return []string{program}
		}
		out := []string{dir}
		if prefix == local {
			for _, d := range []string{"lib", "lib64", "libexec", "include", filepath.Join("share", filepath.Base(program))} {
				if p := filepath.Join(prefix, d); isDir(p) {
					out = append(out, p)
				}
			}
		}
		return out
	}
	return []string{prefix}
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// hidden lists what a job must not see although a folder around it is
// visible. bound are the visible folders besides the system's.
func (r *Runner) hidden(bound []string) []string {
	out := slices.Concat(r.privFiles, r.privDirs)
	return append(out, r.hiddenIn(bound)...)
}

func (r *Runner) hiddenIn(bound []string) []string {
	var out []string
	for _, h := range r.Hide {
		if slices.ContainsFunc(append([]string{"/usr", "/etc", "/opt"}, bound...), func(b string) bool { return within(h, b) }) && isDir(h) {
			out = append(out, h)
		}
	}
	for _, b := range bound {
		for _, name := range []string{"credentials", "credentials.toml"} { // Cargo's registry tokens
			if p := filepath.Join(b, name); filepath.Base(b) == ".cargo" {
				if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// protectArgs keeps parts of writable folders read-only. The folders on the
// way to them become mount points too: otherwise one could be moved aside and
// replaced.
func protectArgs(dirs, protect []string) []string {
	var args []string
	done := map[string]bool{}
	for _, p := range protect {
		for _, d := range dirs {
			if p == d || !within(p, d) {
				continue
			}
			rel, _ := filepath.Rel(d, filepath.Dir(p))
			at := d
			for _, name := range strings.Split(rel, "/") {
				if at = filepath.Join(at, name); at != d && !done[at] && isDir(at) {
					done[at] = true
					args = append(args, "--bind", at, at)
				}
			}
		}
	}
	for _, p := range protect {
		args = append(args, "--ro-bind-try", p, p)
	}
	return args
}

// hideArgs covers those in bubblewrap.
func (r *Runner) hideArgs(bound []string) []string {
	var args []string
	for _, h := range r.hiddenIn(bound) {
		if isDir(h) {
			args = append(args, "--tmpfs", h)
		} else {
			args = append(args, "--ro-bind", "/dev/null", h)
		}
	}
	return args
}
