package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
}

func (m nodeManifest) declaresDependencies() bool {
	return len(m.Dependencies)+len(m.DevDependencies)+len(m.OptionalDependencies)+len(m.PeerDependencies) > 0
}

type nodeProject struct{ root, manager, lock string }

func nodeWorkspace(dir string, m nodeManifest) ([]string, error) {
	var list struct{ Packages []string }
	var err error
	if _, err := os.Stat(filepath.Join(dir, "pnpm-lock.yaml")); err == nil {
		data, err := os.ReadFile(filepath.Join(dir, "pnpm-workspace.yaml"))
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

func workspaceContains(dir, member string, m nodeManifest) (bool, error) {
	patterns, err := nodeWorkspace(dir, m)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(dir, member)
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

var nodeLocks = map[string]string{"package-lock.json": "npm", "npm-shrinkwrap.json": "npm", "pnpm-lock.yaml": "pnpm", "yarn.lock": "yarn"}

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
		owner := member == dir
		if !owner && member != "" {
			owner, err = workspaceContains(dir, member, manifest)
			if err != nil {
				return project, fmt.Errorf("workspace at %s: %w", dir, err)
			}
		}
		if owner {
			if manifest.hasGitDependency() {
				return project, fmt.Errorf("%s: Git dependency installs may run packaging scripts and are unsupported", file)
			}
			required = required || manifest.declaresDependencies()
			project.root = dir
			if manifest.Manager != "" {
				manager, _, _ := strings.Cut(manifest.Manager, "@")
				if project.manager != "" && manager != project.manager {
					return project, fmt.Errorf("conflicting packageManager in %s", file)
				}
				project.manager = manager
			}
			for lock, manager := range nodeLocks {
				if _, err := os.Stat(filepath.Join(dir, lock)); errors.Is(err, os.ErrNotExist) {
					continue
				} else if err != nil {
					return project, err
				}
				if project.lock != "" || project.manager != "" && project.manager != manager {
					return project, fmt.Errorf("conflicting lockfiles or packageManager in %s (%s)", dir, lock)
				}
				project.lock = lock
				project.manager = manager
			}
			if project.lock != "" {
				break
			}
		}
		if dir == boundary || filepath.Dir(dir) == dir {
			break
		}
	}
	if !required {
		return nodeProject{}, nil
	}
	if project.lock == "" {
		return project, fmt.Errorf("%s declares dependencies but has no applicable lockfile (package-lock.json, npm-shrinkwrap.json, pnpm-lock.yaml or yarn.lock)", member)
	}
	return project, nil
}

// Package managers can prepare git repositories by running a separate pack
// command, independent of the outer install's lifecycle-script controls.
var gitSource = regexp.MustCompile(`(?i)(\bgit[+:@]|ssh://|github:|gitlab:|bitbucket:|https?://[^\s"']+\.git\b|\.git#)`)
var githubShorthand = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+(#.*)?$`)

func (m nodeManifest) hasGitDependency() bool {
	for _, deps := range []map[string]string{m.Dependencies, m.DevDependencies, m.OptionalDependencies, m.PeerDependencies} {
		for _, spec := range deps {
			if gitSource.MatchString(spec) || githubShorthand.MatchString(spec) {
				return true
			}
		}
	}
	return false
}
