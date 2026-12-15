package bundle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLockConcurrentFirstBuilds(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "uv.lock")
	req := Request{WorkingDirectory: root, Entrypoint: filepath.Join(root, "handler")}
	var calls atomic.Int32
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			err := req.ensureLock(t.Context(), path, func() ([]byte, error) {
				calls.Add(1)
				return []byte("complete"), nil
			})
			if err != nil {
				t.Error(err)
				return
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "complete" {
				t.Errorf("read lock %q: %v", data, err)
			}
		})
	}
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatalf("resolved %d times", calls.Load())
	}
}

func TestLockAnotherProcessWins(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "package-lock.json")
	req := Request{WorkingDirectory: root, Entrypoint: filepath.Join(root, "handler")}
	err := req.ensureLock(t.Context(), path, func() ([]byte, error) {
		return []byte("our candidate"), os.WriteFile(path, []byte("existing lock"), 0644)
	})
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "existing lock" {
		t.Fatalf("replaced lock %q: %v", data, err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatalf("unexpected files: %v, %v", files, err)
	}
}

func TestLockFailedResolutionCanRetry(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Gemfile.lock")
	req := Request{WorkingDirectory: root, Entrypoint: filepath.Join(root, "handler")}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for _, resolve := range []func() ([]byte, error){
		func() ([]byte, error) { return nil, errors.New("registry unavailable") },
		func() ([]byte, error) { return nil, nil },
		func() ([]byte, error) { cancel(); return []byte("cancelled"), nil },
	} {
		if err := req.ensureLock(ctx, path, resolve); err == nil {
			t.Fatal("accepted failed resolution")
		}
		if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
			t.Fatalf("partial lock or temporary files: %v, %v", files, err)
		}
	}
	if err := req.ensureLock(t.Context(), path, func() ([]byte, error) { return []byte("retry"), nil }); err != nil {
		t.Fatal(err)
	}
}
