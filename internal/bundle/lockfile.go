package bundle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sync/singleflight"
)

// Handlers in the same workspace can be planned concurrently. Share only
// initial resolution. Every builder still checks the resulting lock itself.
var lockGeneration singleflight.Group

func (req Request) ensureLock(ctx context.Context, path string, generate func() ([]byte, error)) error {
	_, err, _ := lockGeneration.Do(path, func() (any, error) {
		info, err := os.Lstat(path)
		switch {
		case err == nil:
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return nil, fmt.Errorf("expected a non-empty regular lockfile at %s", path)
			}
			return nil, nil
		case !os.IsNotExist(err):
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := req.checkLockDirectory(filepath.Dir(path)); err != nil {
			return nil, err
		}
		data, err := generate()
		if err != nil {
			return nil, fmt.Errorf("generate missing lockfile %s: %w", path, err)
		}
		if len(bytes.TrimSpace(data)) == 0 {
			return nil, fmt.Errorf("generated empty lockfile for %s", path)
		}
		if err := publishLock(ctx, path, data); err != nil {
			return nil, fmt.Errorf("create %s in a writable checkout or commit the lockfile before planning: %w", path, err)
		}
		return nil, nil
	})
	return err
}

// Read existing parent locks, but restrict new files to the project. For an
// explicit handler outside the project only its own directory is in scope.
func (req Request) checkLockDirectory(dir string) error {
	boundary := req.WorkingDirectory
	if rel, err := filepath.Rel(boundary, req.Entrypoint); err != nil || !filepath.IsLocal(rel) {
		boundary = filepath.Dir(req.Entrypoint)
	}
	root, err := filepath.EvalSymlinks(boundary)
	if err != nil {
		return err
	}
	owner, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(root, owner); err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("cannot create a lockfile in %s outside working_directory %s, commit it before planning", dir, boundary)
	}
	return nil
}

// Link a complete file into place without replacing another process's lock.
// The losing process must use the winner's file for its frozen install.
func publishLock(ctx context.Context, path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".packager-lock-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil {
		if os.IsExist(err) {
			info, statErr := os.Lstat(path)
			if statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return nil
			}
		}
		return err
	}
	return nil
}
