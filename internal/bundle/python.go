package bundle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func buildPython(ctx context.Context, req Request) ([]File, error) {
	files, err := scriptFiles(req)
	if err != nil {
		return nil, err
	}
	source, err := pythonSource(req, files[0].Data)
	if err != nil || source.path == "" {
		return files, err
	}

	stage, err := os.MkdirTemp(req.OutputDirectory, ".python-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	requirements, err := source.requirements(ctx, req, stage)
	if err != nil {
		return nil, err
	}

	// Lambda's Python 3.12+ runs on AL2023 (glibc 2.34). Earlier versions
	// run on AL2. Use the older manylinux2014 baseline on those runtimes.
	version := runtimeVersion(req.TargetRuntime)
	platform := "x86_64-manylinux_2_34"
	if version == "3.10" || version == "3.11" {
		platform = "x86_64-manylinux2014"
	}
	target := filepath.Join(stage, "packages")
	_, err = runTool(ctx, filepath.Dir(source.path), []string{"UV_COMPILE_BYTECODE=false"}, "uv",
		"pip", "install", "--target", target, "--only-binary", ":all:", "--link-mode", "copy",
		"--python-version", version, "--python-platform", platform, "-r", requirements)
	if err != nil {
		return nil, fmt.Errorf("install Linux x86-64 wheels for %s using uv (%s): %w", req.TargetRuntime, source.path, err)
	}
	deps, err := filesFromDirectory(target, "")
	if err != nil {
		return nil, err
	}
	// uv's install lock and host-specific launcher scripts are not imports.
	deps = slices.DeleteFunc(deps, func(f File) bool {
		return f.Path == ".lock" || strings.HasPrefix(f.Path, "bin/") || strings.HasPrefix(f.Path, "Scripts/")
	})
	return append(files, deps...), nil
}

type pythonDependencies struct {
	path    string
	project string
}

func pythonSource(req Request, script []byte) (pythonDependencies, error) {
	var sources []pythonDependencies
	for line := range bytes.Lines(script) {
		if string(bytes.TrimRight(line, "\r\n")) == "# /// script" {
			sources = append(sources, pythonDependencies{path: req.Entrypoint})
			break
		}
	}

	// A requirements file belongs to handlers in its own directory. A real
	// Python project also owns scripts nested under it (e.g. in src/).
	txt := filepath.Join(filepath.Dir(req.Entrypoint), "requirements.txt")
	if _, err := os.Stat(txt); err == nil {
		sources = append(sources, pythonDependencies{path: txt})
	} else if !os.IsNotExist(err) {
		return pythonDependencies{}, err
	}
	for dir := range scriptDirectories(req) {
		path := filepath.Join(dir, "pyproject.toml")
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return pythonDependencies{}, err
		}
		var metadata struct {
			Project *struct {
				Name string `toml:"name"`
			} `toml:"project"`
		}
		if err := toml.Unmarshal(data, &metadata); err != nil {
			return pythonDependencies{}, fmt.Errorf("read %s: %w", path, err)
		}
		if metadata.Project != nil {
			if metadata.Project.Name == "" {
				return pythonDependencies{}, fmt.Errorf("missing project.name in %s", path)
			}
			sources = append(sources, pythonDependencies{path: path, project: metadata.Project.Name})
			break
		}
	}

	switch len(sources) {
	case 0:
		return pythonDependencies{}, nil
	case 1:
		return sources[0], nil
	default:
		var paths []string
		for _, s := range sources {
			paths = append(paths, s.path)
		}
		return pythonDependencies{}, fmt.Errorf("multiple Python dependency declarations for %s: %s", req.Entrypoint, strings.Join(paths, ", "))
	}
}

func pythonWorkspace(ctx context.Context, dir string) (string, error) {
	out, err := runTool(ctx, dir, nil, "uv", "workspace", "dir", "--project", dir)
	if err != nil {
		return "", fmt.Errorf("find uv workspace for %s: %w", dir, err)
	}
	root := strings.TrimRight(string(out), "\r\n")
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("invalid uv workspace directory %q for %s", root, dir)
	}
	return filepath.Clean(root), nil
}

func (s pythonDependencies) requirements(ctx context.Context, req Request, stage string) (string, error) {
	if filepath.Base(s.path) == "requirements.txt" {
		return s.path, nil
	}
	dir := filepath.Dir(s.path)
	version := runtimeVersion(req.TargetRuntime)
	lock := s.path + ".lock"
	if s.project != "" {
		// A workspace owns one lock, even if a member has its own uv.lock.
		root, err := pythonWorkspace(ctx, dir)
		if err != nil {
			return "", err
		}
		lock = filepath.Join(root, "uv.lock")
	}
	if err := req.ensureLock(ctx, lock, func() ([]byte, error) {
		return s.generateLock(ctx, req, lock, version)
	}); err != nil {
		return "", err
	}

	args := []string{"export", "--locked", "--no-build", "--no-default-groups", "--python", version}
	if s.project != "" {
		args = append(args, "--project", dir, "--package", s.project, "--no-emit-project")
	} else {
		data, err := os.ReadFile(lock)
		if err != nil {
			return "", fmt.Errorf("read script lock for %s: %w", s.path, err)
		}
		// uv export only warns for an incompatible script interpreter.
		var metadata struct {
			RequiresPython string `toml:"requires-python"`
		}
		if err := toml.Unmarshal(data, &metadata); err != nil {
			return "", fmt.Errorf("read %s: %w", lock, err)
		}
		if spec := metadata.RequiresPython; spec != "" {
			args[len(args)-1] = "==" + version + ".*," + spec
		}
		args = append(args, "--script", s.path)
	}
	out, err := runTool(ctx, dir, nil, "uv", args...)
	if err != nil {
		return "", fmt.Errorf("export locked dependencies for %s with Python %s: %w", s.path, version, err)
	}
	path := filepath.Join(stage, "requirements.txt")
	return path, os.WriteFile(path, out, 0o600)
}

// uv lock writes beside its input. Resolve in isolation so only ensureLock
// can publish a lock in the checkout, even if another process creates one.
func (s pythonDependencies) generateLock(ctx context.Context, req Request, lock, version string) ([]byte, error) {
	work, err := os.MkdirTemp("", "packager-uv-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	args := []string{"lock", "--no-build", "--python", version}
	if s.project != "" {
		if err := copyProject(filepath.Dir(lock), work, req.OutputDirectory, ".venv", "__pycache__"); err != nil {
			return nil, err
		}
		// TMPDIR can itself be inside a workspace with broad member globs.
		root, err := pythonWorkspace(ctx, work)
		if err != nil {
			return nil, err
		}
		owner, ownerErr := os.Stat(root)
		staged, stagedErr := os.Stat(work)
		if ownerErr != nil || stagedErr != nil || !os.SameFile(owner, staged) {
			return nil, fmt.Errorf("temporary directory %s belongs to uv workspace %s", work, root)
		}
		args = append(args, "--project", work)
	} else {
		data, err := os.ReadFile(s.path)
		if err != nil {
			return nil, err
		}
		script := filepath.Join(work, filepath.Base(s.path))
		if err := os.WriteFile(script, data, 0o600); err != nil {
			return nil, err
		}
		args = append(args, "--script", script)
	}
	if _, err := runTool(ctx, work, nil, "uv", args...); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(work, filepath.Base(lock)))
}
