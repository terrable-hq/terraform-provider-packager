package bundle

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Snapshot only regular project files. Installing into this tree keeps
// package managers away from the caller's dependency and build directories.
func copyProject(src, dst, output string, skip ...string) error {
	return filepath.WalkDir(src, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, file)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			if rel != "." && (file == output || file == dst || slices.Contains([]string{".git", ".terraform", ".terrable", "node_modules"}, d.Name()) || slices.Contains(skip, d.Name())) {
				return filepath.SkipDir
			}
			return os.MkdirAll(to, 0755)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("cannot stage non-regular project file %q", file)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		in, err := os.Open(file)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644|info.Mode().Perm()&0111)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}

// Local file dependencies, workspace sources and manager configuration all
// affect a prepared workspace. Never reuse it merely because a lock matches.
func projectDigest(root string) ([32]byte, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %d %d\n", rel, info.Mode(), info.Size())
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(h, file)
		return err
	})
	return [32]byte(h.Sum(nil)), err
}
