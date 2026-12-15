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

type nodeAction int

const (
	resolveNodeLock nodeAction = iota
	restoreNodeLock
)

// Only an isolated copy with no lock is allowed to resolve new versions.
// Disabling lifecycle scripts applies to both passes, even in CI.
func (p nodeProject) runManager(ctx context.Context, dir string, action nodeAction) error {
	env := []string{"npm_config_ignore_scripts=true", "YARN_ENABLE_SCRIPTS=false", "COREPACK_ENABLE_AUTO_PIN=0", "GIT_ALLOW_PROTOCOL="}
	var args []string
	switch p.manager {
	case "npm":
		args = []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund"}
		if action == resolveNodeLock {
			args = []string{"install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund"}
		}
	case "pnpm":
		args = []string{"install", "--ignore-scripts"}
		if action == resolveNodeLock {
			args = append(args, "--lockfile-only", "--no-frozen-lockfile")
		} else {
			args = append(args, "--frozen-lockfile")
		}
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
			// Corepack can select Classic when a modern project's
			// packageManager field is missing. Never write a v1 lock there.
			if _, err := os.Stat(filepath.Join(dir, ".yarnrc.yml")); err == nil {
				return fmt.Errorf("Yarn Classic cannot use .yarnrc.yml, set packageManager to your Yarn 3 or 4 version in package.json")
			}
			args = []string{"install", "--ignore-scripts", "--non-interactive"}
			if action == restoreNodeLock {
				data, err := p.readLock(dir)
				if err != nil {
					return err
				}
				if bytes.Contains(data, []byte("__metadata:")) {
					return fmt.Errorf("Yarn Classic cannot use this modern yarn.lock, select Yarn 3 or 4 in packageManager")
				}
				args = append(args, "--frozen-lockfile")
			}
		case "3", "4":
			args = []string{"install", "--mode=skip-build"}
			if action == resolveNodeLock {
				env = append(env, "YARN_ENABLE_IMMUTABLE_INSTALLS=false")
			} else {
				args = append(args, "--immutable")
			}
		default:
			return fmt.Errorf("cannot guarantee disabled install scripts for Yarn %s", major)
		}
	default:
		return fmt.Errorf("unsupported package manager %s", p.manager)
	}
	_, err := runTool(ctx, dir, env, p.manager, args...)
	return err
}

func (p nodeProject) readLock(dir string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, p.lock))
	if err != nil {
		return nil, err
	}
	if gitSource.Match(data) {
		return nil, fmt.Errorf("%s: Git dependency installs may run packaging scripts and are unsupported", p.lock)
	}
	return data, nil
}

func (p nodeProject) generateLock(ctx context.Context, output string) ([]byte, error) {
	stage, err := os.MkdirTemp("", "packager-node-lock-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	if err := copyProject(p.root, stage, output); err != nil {
		return nil, err
	}
	if err := checkNodeSources(stage); err != nil {
		return nil, err
	}
	if err := p.runManager(ctx, stage, resolveNodeLock); err != nil {
		return nil, err
	}
	return p.readLock(stage)
}

func (p nodeProject) install(ctx context.Context, dir string) error {
	before, err := p.readLock(dir)
	if err != nil {
		return err
	}
	if err := p.runManager(ctx, dir, restoreNodeLock); err != nil {
		return fmt.Errorf("restore %s with install scripts disabled (if the manifest changed, update and commit the lockfile): %w", p.lock, err)
	}
	after, err := os.ReadFile(filepath.Join(dir, p.lock))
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
	if err := r.ensureLock(ctx, filepath.Join(p.root, p.lock), func() ([]byte, error) {
		return p.generateLock(ctx, r.OutputDirectory)
	}); err != nil {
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
