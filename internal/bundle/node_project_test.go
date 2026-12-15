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
	if _, err := Build(t.Context(), r); err == nil || !strings.Contains(err.Error(), "lockfile") {
		t.Fatalf("unrelated lock accepted: %v", err)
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
		if _, err := discoverNode(r); err == nil {
			t.Fatal("unrelated workspace accepted", tc)
		}
		r.WorkingDirectory = filepath.Join(root, "terraform")
		writeSource(t, root, "package.json", `{"workspaces":["packages/*"]}`)
		if _, err := discoverNode(r); err == nil {
			t.Fatal("followed a lock outside the project")
		}
	}
}

func TestNodeRejectsGitPreparation(t *testing.T) {
	for _, spec := range []string{"owner/package", "github:owner/package", "git+ssh://host/pkg.git#tag", "https://github.com/example/repo.git"} {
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
