package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type nodeManifest struct {
	Manager              string          `json:"packageManager"`
	Workspaces           json.RawMessage `json:"workspaces"`
	Dependencies         map[string]string
	DevDependencies      map[string]string
	OptionalDependencies map[string]string
	PeerDependencies     map[string]string
	Resolutions          map[string]string
	Overrides            json.RawMessage
	PNPM                 struct{ Overrides json.RawMessage }
}

func (m nodeManifest) declaresDependencies() bool {
	return len(m.Dependencies)+len(m.DevDependencies)+len(m.OptionalDependencies)+len(m.PeerDependencies) > 0
}

type nodeProject struct{ root, manager, lock string }

func (p nodeProject) workspacePatterns(m nodeManifest) ([]string, error) {
	var list struct{ Packages []string }
	var err error
	if p.manager == "pnpm" {
		data, err := os.ReadFile(filepath.Join(p.root, "pnpm-workspace.yaml"))
		if err == nil {
			if err = yaml.Unmarshal(data, &list); err != nil {
				return nil, err
			}
			if list.Packages == nil {
				return []string{"**"}, nil
			}
			return list.Packages, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, nil
	}
	if len(m.Workspaces) == 0 {
		return nil, nil
	}
	if m.Workspaces[0] == '[' {
		err = json.Unmarshal(m.Workspaces, &list.Packages)
	} else {
		err = json.Unmarshal(m.Workspaces, &list)
	}
	return list.Packages, err
}

func workspaceMatch(glob, name string) (bool, error) {
	head, tail, more := strings.Cut(glob, "/")
	part, rest, nested := strings.Cut(name, "/")
	if head == "**" {
		if !more {
			return true, nil
		}
		ok, err := workspaceMatch(tail, name)
		if err != nil || ok || !nested {
			return ok, err
		}
		return workspaceMatch(glob, rest)
	}
	ok, err := path.Match(head, part)
	if err != nil || !ok || more != nested {
		return false, err
	}
	if !more {
		return true, nil
	}
	return workspaceMatch(tail, rest)
}

func (p nodeProject) workspaceContains(member string, m nodeManifest) (bool, error) {
	patterns, err := p.workspacePatterns(m)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(p.root, member)
	if err != nil {
		return false, err
	}
	found := false
	for _, pattern := range patterns {
		glob, exclude := strings.CutPrefix(pattern, "!")
		ok, err := workspaceMatch(strings.TrimSuffix(strings.TrimPrefix(glob, "./"), "/"), filepath.ToSlash(rel))
		if err != nil {
			return false, err
		}
		if ok && exclude {
			return false, nil
		}
		found = found || ok
	}
	return found, nil
}

// Each manager's first entry is the default for a new project.
var nodeLocks = []struct{ file, manager string }{
	{"pnpm-lock.yaml", "pnpm"},
	{"yarn.lock", "yarn"},
	{"package-lock.json", "npm"},
	{"npm-shrinkwrap.json", "npm"},
}

// Identify the manager before checking membership. pnpm uses its own
// workspace file even on the first plan, when no lock exists yet.
func nodeProjectAt(dir string, m nodeManifest) (nodeProject, error) {
	manager, _, _ := strings.Cut(m.Manager, "@")
	p := nodeProject{root: dir, manager: manager}
	for _, candidate := range nodeLocks {
		lock, tool := candidate.file, candidate.manager
		if _, err := os.Lstat(filepath.Join(dir, lock)); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return p, err
		}
		if p.lock != "" || p.manager != "" && p.manager != tool {
			return p, fmt.Errorf("conflicting lockfiles or packageManager in %s (%s)", dir, lock)
		}
		p.lock, p.manager = lock, tool
	}
	if p.manager == "" {
		for _, hint := range []struct{ file, tool string }{
			{"pnpm-workspace.yaml", "pnpm"}, {".yarnrc.yml", "yarn"}, {".yarnrc", "yarn"},
		} {
			file, tool := hint.file, hint.tool
			if _, err := os.Stat(filepath.Join(dir, file)); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return p, err
			}
			if p.manager != "" && p.manager != tool {
				return p, fmt.Errorf("ambiguous package manager in %s, set packageManager in package.json", dir)
			}
			p.manager = tool
		}
	}
	return p, nil
}

func discoverNode(r Request) (nodeProject, error) {
	var member string
	var project nodeProject
	var required bool
	boundary := r.WorkingDirectory
	if rel, err := filepath.Rel(boundary, r.Entrypoint); err != nil || !filepath.IsLocal(rel) {
		boundary = filepath.Dir(r.Entrypoint)
	}
	for dir := filepath.Dir(r.Entrypoint); ; dir = filepath.Dir(dir) {
		var manifest nodeManifest
		file := filepath.Join(dir, "package.json")
		data, err := os.ReadFile(file)
		if err == nil {
			if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &manifest); err != nil {
				return project, fmt.Errorf("%s: %w", file, err)
			}
			if member == "" {
				member = dir
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return project, err
		}
		candidate, projectErr := nodeProjectAt(dir, manifest)
		owner := member == dir
		if !owner && member != "" {
			owner, err = candidate.workspaceContains(member, manifest)
			// With conflicting hints either workspace format could own this
			// member. A conflict must not create a new child lock instead.
			if !owner && err == nil && projectErr != nil {
				other := nodeProject{root: dir}
				if candidate.manager != "pnpm" {
					other.manager = "pnpm"
				}
				owner, err = other.workspaceContains(member, manifest)
			}
			if err != nil {
				return project, fmt.Errorf("workspace at %s: %w", dir, err)
			}
		}
		if owner {
			if manifest.hasGitDependency() {
				return project, fmt.Errorf("%s: Git dependency installs may run packaging scripts and are unsupported", file)
			}
			required = required || manifest.declaresDependencies()
			if projectErr != nil {
				return project, projectErr
			}
			if candidate.manager == "" {
				candidate.manager = project.manager
			} else if project.manager != "" && candidate.manager != project.manager {
				return project, fmt.Errorf("conflicting package managers for %s and %s", member, dir)
			}
			project = candidate
			if project.lock != "" {
				break
			}
		}
		if dir == boundary || filepath.Dir(dir) == dir {
			break
		}
	}
	// After the last dependency is removed, a lock can still own the
	// project. Keep stale node_modules out of that build too.
	if !required && project.lock == "" {
		return nodeProject{}, nil
	}
	if project.manager == "" {
		project.manager = "npm"
	}
	if project.lock == "" {
		for _, candidate := range nodeLocks {
			if candidate.manager == project.manager {
				project.lock = candidate.file
				return project, nil
			}
		}
		return project, fmt.Errorf("unsupported package manager %q in %s", project.manager, project.root)
	}
	return project, nil
}

// Package managers can prepare git repositories by running a separate pack
// command, independent of the outer install's lifecycle-script controls.
var gitSource = regexp.MustCompile(`(?i)(git\+[a-z]+://|git://|ssh://|(?:^|[\s:"'=@])git@[\w.-]+:|(?:github|gitlab|bitbucket):[\w.-]+/|https?://[^\s"']+\.git\b|\.git#)`)
var githubShorthand = regexp.MustCompile(`(?i)^(?:https?://github\.com/)?[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+/?(#.*)?$`)

func (m nodeManifest) hasGitDependency() bool {
	if gitSource.Match(m.Overrides) || gitSource.Match(m.PNPM.Overrides) {
		return true
	}
	for _, deps := range []map[string]string{m.Dependencies, m.DevDependencies, m.OptionalDependencies, m.PeerDependencies, m.Resolutions} {
		for _, spec := range deps {
			if gitSource.MatchString(spec) || githubShorthand.MatchString(spec) {
				return true
			}
		}
	}
	return false
}

// On the first resolution there is no lock to inspect. Check the staged
// workspace and local file dependencies before a manager can pack a Git repo.
func checkNodeSources(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "package.json" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var manifest nodeManifest
		if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &manifest); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if manifest.hasGitDependency() {
			return fmt.Errorf("%s: Git dependency installs may run packaging scripts and are unsupported", path)
		}
		return nil
	})
}
