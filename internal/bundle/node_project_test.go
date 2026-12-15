package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeProjectOwnership(t *testing.T) {
	root := t.TempDir()
	m := "packages/api"
	writeSource(t, root, "package.json", `{"workspaces":["other/*"]}`)
	writeSource(t, root, "yarn.lock", "")
	writeSource(t, root, m+"/package.json", `{"dependencies":{"fixture":"1"}}`)
	writeSource(t, root, m+"/node_modules/fixture/index.js", "exports.x=1")
	writeSource(t, root, m+"/src/main.js", "exports.handler = require('fixture')")
	r := Request{Name: "f", Entrypoint: filepath.Join(root, m, "src", "main.js"), TargetRuntime: "nodejs22.x", WorkingDirectory: root}
	if p, err := discoverNode(r); err != nil || p.root != filepath.Join(root, m) || p.lock != "package-lock.json" {
		t.Fatalf("expected a local npm lock, got %+v: %v", p, err)
	}
	writeSource(t, root, "package.json", `{"workspaces":{"packages":["packages/**"]}}`)
	p, err := discoverNode(r)
	if err != nil || p.manager != "yarn" || p.root != root {
		t.Fatalf("missing workspace: %+v, %v", p, err)
	}
	writeSource(t, root, "package-lock.json", "{}")
	if _, err := discoverNode(r); err == nil {
		t.Fatal("accepted conflicting lockfiles")
	}
}

func TestNodeSharesOnlyUnchangedInstalls(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("requires npm")
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../tests/lambda/node")); err != nil {
		t.Fatal(err)
	}
	session := &Session{}
	defer session.Close()
	r := Request{Name: "handler", WorkingDirectory: root, TargetRuntime: "nodejs24.x", Entrypoint: "handler.ts", Session: session}
	writeSource(t, root, "second.ts", `export {handler} from "./handler"`)
	build := func(want int) Result {
		result, err := Build(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		session.installs.Range(func(k, v any) bool { n++; return true })
		if n != want {
			t.Fatalf("got %d installations, want %d", n, want)
		}
		return result
	}
	build(1)
	r.Entrypoint = "second.ts"
	a := build(1)
	writeSource(t, root, "message.js", `export const message = () => "changed"`)
	if b := build(2); a.Base64SHA256 == b.Base64SHA256 {
		t.Fatal("stale shared source")
	}
	// npm can accept a lock with unused entries. Never fall back to the
	// checkout's old dependency after removing the final declaration.
	writeSource(t, root, "package.json", `{"private":true}`)
	writeSource(t, root, "node_modules/upper-case/index.js", "module.exports = 'obsolete'")
	writeSource(t, root, "second.ts", "exports.handler = require('upper-case')")
	if _, err := Build(t.Context(), r); err == nil {
		t.Fatal("bundled an obsolete local package after removing the last dependency")
	}
}

func TestNodeBoundedManagerDiscovery(t *testing.T) {
	for _, tc := range []struct{ manifest, lock string }{
		{`{"workspaces":["packages/*"]}`, "pnpm-lock.yaml"},
		{"{}", "package-lock.json"},
	} {
		root := t.TempDir()
		writeSource(t, root, "package.json", tc.manifest)
		writeSource(t, root, tc.lock, "")
		if tc.lock == "package-lock.json" {
			writeSource(t, root, "pnpm-workspace.yaml", "packages: ['packages/*']")
		}
		writeSource(t, root, "packages/app/package.json", `{"dependencies":{"is-odd":"3.0.1"}}`)
		r := Request{WorkingDirectory: root, Entrypoint: filepath.Join(root, "packages/app/handler.js")}
		if p, err := discoverNode(r); err != nil || p.root != filepath.Join(root, "packages", "app") {
			t.Fatalf("unrelated workspace accepted: %+v %v", p, err)
		}
		r.WorkingDirectory = filepath.Join(root, "terraform")
		writeSource(t, root, "package.json", `{"workspaces":["packages/*"]}`)
		if p, err := discoverNode(r); err != nil || p.root != filepath.Dir(r.Entrypoint) {
			t.Fatalf("followed a lock outside the project: %+v %v", p, err)
		}
	}
}

func TestNodeRejectsGitPreparation(t *testing.T) {
	for _, line := range []string{"simple-git@3.0.0:", "simple-git:", "isomorphic-git@npm:1.0.0"} {
		if gitSource.MatchString(line) {
			t.Errorf("registry entry mistaken for Git: %q", line)
		}
	}
	for _, spec := range []string{"owner/package", "github:owner/package", "git+ssh://host/pkg.git#tag", "git@github.com:owner/repo", "git://host/repo", "https://github.com/example/repo.git", "https://github.com/example/repo#main"} {
		if !(nodeManifest{Dependencies: map[string]string{"module": spec}}).hasGitDependency() {
			t.Errorf("missed %q", spec)
		}
	}
	root := t.TempDir()
	writeSource(t, root, "yarn.lock", "resolution: package@git+https://github.com/example/repo.git#commit=123")
	t.Setenv("PATH", t.TempDir())
	p := nodeProject{manager: "yarn", lock: "yarn.lock"}
	if err := p.install(t.Context(), root); err == nil || !strings.Contains(err.Error(), "Git dependency") {
		t.Fatalf("expected rejection before invoking yarn, got %v", err)
	}
}

func TestNodeFirstLockSelection(t *testing.T) {
	for _, tc := range []struct{ manager, config, lock string }{
		{"", "", "package-lock.json"},
		{"yarn@4.19.0", "", "yarn.lock"},
		{"", ".yarnrc.yml", "yarn.lock"},
		{"pnpm@10.32.1", "", "pnpm-lock.yaml"},
		{"", "pnpm-workspace.yaml", "pnpm-lock.yaml"},
	} {
		root := t.TempDir()
		writeSource(t, root, "package.json", `{"packageManager":"`+tc.manager+`","dependencies":{"is-odd":"3.0.1"}}`)
		if tc.config != "" {
			writeSource(t, root, tc.config, "")
		}
		r := Request{WorkingDirectory: root, Entrypoint: filepath.Join(root, "index.js")}
		p, err := discoverNode(r)
		if err != nil || p.lock != tc.lock || p.root != root {
			t.Fatalf("%+v selected %+v: %v", tc, p, err)
		}
	}

	root := t.TempDir()
	writeSource(t, root, "pnpm-workspace.yaml", "packages: ['handlers/**']")
	writeSource(t, root, "handlers/api/package.json", `{"dependencies":{"is-odd":"3.0.1"}}`)
	r := Request{WorkingDirectory: root, Entrypoint: filepath.Join(root, "handlers/api/index.js")}
	if p, err := discoverNode(r); err != nil || p.root != root || p.lock != "pnpm-lock.yaml" {
		t.Fatalf("expected a shared pnpm lock: %+v %v", p, err)
	}
	writeSource(t, root, ".yarnrc.yml", "")
	if _, err := discoverNode(r); err == nil {
		t.Fatal("ambiguous workspace manager accepted")
	}
	writeSource(t, root, "pnpm-lock.yaml", "lockfileVersion: '9.0'")
	writeSource(t, root, "yarn.lock", "# yarn lockfile v1")
	if _, err := discoverNode(r); err == nil {
		t.Fatal("conflicting workspace locks should not create a child lock")
	}
}

func TestNodeFirstLockChecksWorkspaceBeforeResolution(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "package.json", `{"private":true,"workspaces":["packages/*"]}`)
	writeSource(t, root, "packages/api/package.json", `{"dependencies":{"is-odd":"3.0.1"}}`)
	writeSource(t, root, "packages/other/package.json", `{"dependencies":{"trap":"github:owner/repo"}}`)
	t.Setenv("PATH", t.TempDir())
	p := nodeProject{root: root, manager: "yarn", lock: "yarn.lock"}
	if _, err := p.generateLock(t.Context(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "Git dependency") {
		t.Fatalf("expected Git rejection before launching Yarn: %v", err)
	}
}
