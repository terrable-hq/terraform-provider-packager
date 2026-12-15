package bundle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// A Session lives for one provider process. Builds from other Terraform
// invocations never share mutable directories or wait on stale lock files.
type Session struct{ installs sync.Map }
type installKey struct {
	root, target, tool string
	digest             [32]byte
}
type installation struct {
	done chan struct{}
	dir  string
	err  error
}

// Close releases all private workspaces once the provider has stopped serving.
func (s *Session) Close() {
	s.installs.Range(func(k, v any) bool {
		s.installs.Delete(k)
		_ = os.RemoveAll(v.(*installation).dir)
		return true
	})
}

func (p nodeProject) install(ctx context.Context, dir string) error {
	lock := filepath.Join(dir, p.lock)
	before, err := os.ReadFile(lock)
	if err != nil {
		return err
	}
	if gitSource.Match(before) {
		return fmt.Errorf("%s: Git dependency installs may run packaging scripts and are unsupported", p.lock)
	}
	env := []string{"npm_config_ignore_scripts=true", "YARN_ENABLE_SCRIPTS=false", "COREPACK_ENABLE_AUTO_PIN=0"}
	var args []string
	switch p.manager {
	case "npm":
		args = []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund"}
	case "pnpm":
		args = []string{"install", "--frozen-lockfile", "--ignore-scripts"}
		// Avoid junctions in the ephemeral install on Windows. esbuild can
		// otherwise fail to follow pnpm links on hosted runner volumes.
		if runtime.GOOS == "windows" {
			args = append(args, "--config.node-linker=hoisted")
		}
	case "yarn":
		version, err := runTool(ctx, dir, env, "yarn", "--version")
		if err != nil {
			return err
		}
		major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
		switch major {
		case "1":
			args = []string{"install", "--frozen-lockfile", "--ignore-scripts", "--non-interactive"}
		case "3", "4":
			args = []string{"install", "--immutable", "--mode=skip-build"}
		default:
			return fmt.Errorf("cannot guarantee disabled install scripts for Yarn %s", major)
		}
	default:
		return fmt.Errorf("unsupported package manager %s", p.manager)
	}
	if _, err = runTool(ctx, dir, env, p.manager, args...); err != nil {
		return fmt.Errorf("restore %s with install scripts disabled: %w", p.lock, err)
	}
	after, err := os.ReadFile(lock)
	if err != nil || !bytes.Equal(before, after) {
		return fmt.Errorf("installation changed %s, update and commit the lockfile", p.lock)
	}
	return nil
}

func buildNode(ctx context.Context, r Request) ([]File, error) {
	p, err := discoverNode(r)
	if err != nil {
		return nil, err
	}
	if p.root == "" {
		return bundleNode(ctx, r)
	}
	tool, err := exec.LookPath(p.manager)
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp("", "packager-node-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(stage)
		}
	}()
	if err := copyProject(p.root, stage, r.OutputDirectory); err != nil {
		return nil, err
	}
	digest, err := projectDigest(stage)
	if err != nil {
		return nil, err
	}
	session := r.Session
	if session == nil {
		session = &Session{}
		defer session.Close()
	}
	key := installKey{p.root, r.TargetRuntime, tool, digest}
	pending := &installation{done: make(chan struct{}), dir: stage}
	value, loaded := session.installs.LoadOrStore(key, pending)
	shared := value.(*installation)
	if loaded {
		select {
		case <-shared.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else {
		keep = true
		shared.err = p.install(ctx, stage)
		if shared.err != nil {
			session.installs.Delete(key)
			keep = false
		}
		close(shared.done)
	}
	if shared.err != nil {
		return nil, shared.err
	}
	rel, err := filepath.Rel(p.root, r.Entrypoint)
	if err != nil {
		return nil, err
	}
	r.WorkingDirectory = shared.dir
	r.Entrypoint = filepath.Join(shared.dir, rel)
	files, err := bundleNode(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("bundle after locked install (installation scripts are disabled): %w", err)
	}
	return files, nil
}
