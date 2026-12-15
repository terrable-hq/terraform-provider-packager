package bundle

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func writeArchive(ctx context.Context, dir, name string, files []File) (Result, error) {
	if len(files) == 0 {
		return Result{}, errors.New("empty Lambda package")
	}
	slices.SortFunc(files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	tmp, err := os.CreateTemp(dir, ".packager-*.zip")
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	hash := sha256.New()
	archive := zip.NewWriter(io.MultiWriter(tmp, hash))
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if !fs.ValidPath(file.Path) || file.Path == "." || strings.ContainsAny(file.Path, "\\:\x00") || !file.Mode.IsRegular() {
			return Result{}, fmt.Errorf("invalid ZIP entry %q", file.Path)
		}
		for p := file.Path; p != "."; p = path.Dir(p) {
			if seen[p] {
				return Result{}, fmt.Errorf("conflicting ZIP entries %q and %q", p, file.Path)
			}
		}
		seen[file.Path] = true
		h := zip.FileHeader{Name: file.Path, Method: zip.Deflate}
		h.Modified = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
		h.SetMode(file.Mode.Perm())
		w, err := archive.CreateHeader(&h)
		if err != nil {
			return Result{}, err
		}
		if _, err := w.Write(file.Data); err != nil {
			return Result{}, err
		}
	}
	if err := archive.Close(); err != nil {
		return Result{}, err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return Result{}, err
	}
	if err := tmp.Close(); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	digest := hash.Sum(nil)
	dest := filepath.Join(dir, hex.EncodeToString(digest), name+".zip")
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return Result{}, err
	}
	// Concurrent identical builds may publish the same bytes. Leave a valid ZIP
	// in place if a reader on Windows has it open.
	if err := os.Rename(tmp.Name(), dest); err != nil {
		existing, readErr := os.ReadFile(dest)
		if readErr != nil || sha256.Sum256(existing) != [32]byte(digest) {
			return Result{}, fmt.Errorf("publish ZIP: %w", err)
		}
	}
	return Result{ArtifactPath: dest, Size: size, Base64SHA256: base64.StdEncoding.EncodeToString(digest)}, nil
}
