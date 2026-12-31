// Package safepath keeps file access inside a root folder: no absolute
// paths, no "..", and no symbolic links that could lead outside.
package safepath

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutside means a path tried to leave its root.
var ErrOutside = errors.New("path leaves the allowed folder")

// Clean validates a relative path and returns it with forward slashes.
func Clean(rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("invalid path")
	}
	rel = filepath.ToSlash(rel)
	if rel == "" || strings.HasPrefix(rel, "/") || (len(rel) > 1 && rel[1] == ':') {
		return "", fmt.Errorf("%q: paths must be relative: %w", rel, ErrOutside)
	}
	var parts []string
	for _, seg := range strings.Split(rel, "/") {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", fmt.Errorf("%q contains ..: %w", rel, ErrOutside)
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return "", errors.New("empty path")
	}
	return strings.Join(parts, "/"), nil
}

// Join is Clean followed by a join onto root, without touching the disk.
func Join(root, rel string) (string, error) {
	c, err := Clean(rel)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(c)), nil
}

// Resolve returns the absolute path for rel under root, refusing symbolic
// links on any component. With forWrite, missing parent folders are created.
func Resolve(root, rel string, forWrite bool) (string, error) {
	c, err := Clean(rel)
	if err != nil {
		return "", err
	}
	parts := strings.Split(c, "/")
	cur := root
	for i, seg := range parts {
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) && forWrite {
			if i < len(parts)-1 {
				if err := os.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
					return "", err
				}
				continue
			}
			return cur, nil
		}
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%q is a symbolic link: %w", c, ErrOutside)
		}
		if i < len(parts)-1 && !st.IsDir() {
			return "", fmt.Errorf("%q goes through a file", c)
		}
	}
	return cur, nil
}

// Open opens a regular file, refusing links and special files.
func Open(path string) (*os.File, fs.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(st, after) {
		f.Close()
		return nil, nil, fmt.Errorf("%s changed while opening", filepath.Base(path))
	}
	return f, after, nil
}

// ReadRegular reads a regular file of at most limit bytes without following a
// final symbolic link.
func ReadRegular(path string, limit int64) ([]byte, error) {
	f, st, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if limit > 0 && st.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(path), limit)
	}
	if limit <= 0 {
		return io.ReadAll(f)
	}
	return io.ReadAll(io.LimitReader(f, limit))
}
