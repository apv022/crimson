package safepath

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// A solver, kernel or shell may still be running while Crimson works in the
// same folder, and can swap a folder for a link between a check and its use.
// The functions below go through os.Root, so even then nothing outside root
// is read or written.

// OpenIn opens the regular file rel under root, refusing links.
func OpenIn(root, rel string) (*os.File, fs.FileInfo, error) {
	if _, err := Resolve(root, rel, false); err != nil {
		return nil, nil, err
	}
	c, err := Clean(rel)
	if err != nil {
		return nil, nil, err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer r.Close()
	st, err := r.Lstat(c)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", path.Base(c))
	}
	f, err := r.Open(c)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(st, after) {
		f.Close()
		return nil, nil, fmt.Errorf("%s changed while opening", path.Base(c))
	}
	return f, after, nil
}

// ReadIn reads the regular file rel under root, of at most limit bytes when
// limit is positive.
func ReadIn(root, rel string, limit int64) ([]byte, error) {
	f, st, err := OpenIn(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if limit <= 0 {
		return io.ReadAll(f)
	}
	if st.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(rel), limit)
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// MkdirIn makes the folder rel under root with its parents, refusing links.
func MkdirIn(root, rel string, mode fs.FileMode) (string, error) {
	c, err := Clean(rel)
	if err != nil {
		return "", err
	}
	// Resolving a name below it checks every component that exists.
	if _, err := Resolve(root, c, false); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	if err := r.MkdirAll(c, mode); err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(c)), nil
}

// CreateIn writes the file rel under root from src, through a temporary file
// and a rename, and makes missing folders. An existing link of that name is
// refused rather than followed.
func CreateIn(root, rel string, src io.Reader, mode fs.FileMode) (string, error) {
	c, err := Clean(rel)
	if err != nil {
		return "", err
	}
	full, err := Resolve(root, c, false)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err == nil {
		if st, err := os.Lstat(full); err == nil && !st.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", path.Base(c))
		}
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	dir := path.Dir(c)
	if dir != "." {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	tmp := path.Join(dir, ".tmp-"+hex.EncodeToString(id))
	f, err := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, src)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = r.Rename(tmp, c)
	}
	if err != nil {
		_ = r.Remove(tmp)
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(c)), nil
}

// RemoveIn deletes rel under root with everything in it. Links are removed,
// never followed.
func RemoveIn(root, rel string) error {
	c, err := Clean(rel)
	if err != nil {
		return err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.RemoveAll(c)
}
