package bundle

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Use the real managers and lockfiles. The root, workspace and local dependency
// postinstall hooks write outside the staging directory and immediately fail.
func TestNodeInstallIntegration(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to restore Node.js dependencies")
	}
	for _, tc := range []struct{ project, lock, app string }{
		{"npm", "package-lock.json", "."},
		{"pnpm", "pnpm-lock.yaml", "packages/api"},
		{"yarn-classic", "yarn.lock", "."},
		{"yarn-modern", "yarn.lock", "packages/api"},
	} {
		t.Run(tc.project, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join("..", "..", "tests", "fixtures", "node-install", tc.project)
			if err := os.CopyFS(root, os.DirFS(source)); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(t.TempDir(), "install-script-ran")
			t.Setenv("PACKAGER_INSTALL_MARKER", marker)
			t.Cleanup(func() {
				if b, err := os.ReadFile(marker); !os.IsNotExist(err) {
					t.Errorf("install hook executed: %q (%v)", b, err)
				}
			})
			r := Request{
				Name: "messages", TargetRuntime: "nodejs24.x",
				Entrypoint:       filepath.Join(tc.app, "handler.js"),
				WorkingDirectory: root, OutputDirectory: t.TempDir(),
			}
			build := func() (Result, error) {
				t.Helper()
				before := nodeSourceTree(t, root)
				result, err := Build(t.Context(), r)
				if !maps.Equal(before, nodeSourceTree(t, root)) {
					t.Fatal("dependency restore modified the source project")
				}
				return result, err
			}
			first, err := build()
			if err != nil {
				t.Fatal(err)
			}
			// Execute away from the source tree so unresolved imports cannot
			// accidentally use a developer's installed packages.
			out := t.TempDir()
			writeSource(t, out, "index.cjs", readBundle(t, first.ArtifactPath))
			cmd := exec.CommandContext(t.Context(), "node", "-e", `
const { handler } = require("./index.cjs");
require("node:assert/strict").deepEqual([handler(3), handler(4)], [true, false]);
`)
			cmd.Dir = out
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("bundled handler: %v\n%s", err, output)
			}
			if repeat, err := build(); err != nil || repeat != first {
				t.Fatalf("repeat build: %+v, %v, expected %+v", repeat, err, first)
			}

			manifest := filepath.Join(tc.app, "package.json")
			raw, err := os.ReadFile(filepath.Join(root, manifest))
			if err != nil {
				t.Fatal(err)
			}
			writeSource(t, root, manifest, strings.Replace(string(raw), "3.0.1", "3.0.0", 1))
			if _, err := build(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "lock") {
				t.Fatalf("expected a stale lockfile error, got %v", err)
			}

			writeSource(t, root, manifest, string(raw))
			if err := os.Remove(filepath.Join(root, tc.lock)); err != nil {
				t.Fatal(err)
			}
			writeSource(t, root, "node_modules/is-odd/index.js", "module.exports = () => false")
			t.Setenv("CI", "true") // pnpm and modern Yarn normally freeze installs here.
			before := nodeSourceTree(t, root)
			unlocked, err := Build(t.Context(), r)
			if err != nil || unlocked != first {
				t.Fatalf("first build without a lock: %+v, %v, expected %+v", unlocked, err, first)
			}
			after := nodeSourceTree(t, root)
			path := filepath.Join(root, tc.lock)
			if after[path] == "" {
				t.Fatalf("missing generated %s", path)
			}
			delete(after, path)
			if !maps.Equal(before, after) {
				t.Fatal("initial resolution changed more than the lockfile")
			}
			if repeat, err := build(); err != nil || repeat != first {
				t.Fatalf("build with generated lock: %+v, %v, expected %+v", repeat, err, first)
			}
			if tc.project == "yarn-classic" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				writeSource(t, root, ".yarnrc.yml", "nodeLinker: node-modules")
				if _, err := build(); err == nil || !strings.Contains(err.Error(), "Yarn Classic") {
					t.Fatalf("expected refusal to create a Classic lock for modern Yarn, got %v", err)
				}
			}
		})
	}
}

func nodeSourceTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			tree[path] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		tree[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}
