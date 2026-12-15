package lambda_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

type handler struct {
	Entrypoint string
	Runtime    string
	Handler    string
}

// Read projects from disk because go:embed excludes nested Go modules.
// Stage only the declared projects, without local dependencies or build outputs.
type fixtureFS struct {
	fs.FS
	projects map[string]bool
}

func (f fixtureFS) ReadDir(dir string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(f.FS, dir)
	return slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
		name := entry.Name()
		if dir == "." {
			return name != "main.tf" && name != "cases.json" && !f.projects[name]
		}
		switch name {
		case "node_modules", "target", ".terrable", ".terraform":
			return entry.IsDir()
		}
		return false
	}), err
}

func copyFixture(t *testing.T, source fs.FS, dest string) map[string]handler {
	t.Helper()
	raw, err := fs.ReadFile(source, "cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var handlers map[string]handler
	if err := json.Unmarshal(raw, &handlers); err != nil {
		t.Fatal(err)
	}
	if len(handlers) == 0 {
		t.Fatal("cases.json has no deployment cases")
	}
	projects := make(map[string]bool)
	for name, h := range handlers {
		entry := path.Clean(h.Entrypoint)
		project, _, nested := strings.Cut(entry, "/")
		if !nested || !fs.ValidPath(entry) || !filepath.IsLocal(name) || filepath.Base(name) != name ||
			h.Runtime == "" || h.Handler == "" {
			t.Fatalf("invalid Lambda case %q: %+v", name, h)
		}
		projects[project] = true
	}
	if err := os.CopyFS(dest, fixtureFS{source, projects}); err != nil {
		t.Fatal(err)
	}
	for name, h := range handlers {
		if file, err := os.Stat(filepath.Join(dest, h.Entrypoint)); err != nil || !file.Mode().IsRegular() {
			t.Fatalf("%s: missing fixture entrypoint %s", name, h.Entrypoint)
		}
	}
	return handlers
}

func TestCopyFixture(t *testing.T) {
	source := fstest.MapFS{
		"cases.json":                    {Data: []byte(`{"Example":{"entrypoint":"./example/main.go","runtime":"provided.al2023","handler":"bootstrap"}}`)},
		"main.tf":                       {},
		"example/go.mod":                {Data: []byte("module example\n")},
		"example/main.go":               {Data: []byte("package main\n")},
		"example/.config/settings":      {},
		"example/node_modules/local.js": {},
		"example/target/local":          {},
		"other/main.go":                 {},
	}
	root := t.TempDir()
	copyFixture(t, source, root)
	// Compare the files we stage. Windows can report different modification
	// times for the same directory through ReadDir and Stat.
	for _, name := range []string{"cases.json", "main.tf", "example/go.mod", "example/main.go", "example/.config/settings"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !bytes.Equal(data, source[name].Data) {
			t.Fatalf("missing or changed fixture file %s: %v", name, err)
		}
	}
	for _, name := range []string{"example/node_modules", "example/target", "other"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected fixture path %s: %v", name, err)
		}
	}
}

// Both Rust and Go use provided.al2023. Count actual fixture projects, not
// distinct runtime strings, so dropping a case cannot silently reduce coverage.
func TestDeploymentCasesCoverEveryProject(t *testing.T) {
	projects := map[string]bool{}
	for _, h := range copyFixture(t, os.DirFS("."), t.TempDir()) {
		project, _, _ := strings.Cut(path.Clean(h.Entrypoint), "/")
		projects[project] = true
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "__pycache__" && !projects[e.Name()] {
			t.Errorf("missing deployment case for project %s", e.Name())
		}
	}
}
