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

type deploymentCase struct {
	Handler         string
	Runtime         string
	ExpectedHandler string `json:"expected_handler"`
}

// Only extract the file to stage. The AWS handler is an independent expectation.
func (c deploymentCase) sourcePath() string {
	file, _, _ := strings.Cut(c.Handler, ">>")
	return path.Clean(strings.TrimSpace(file))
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

func copyFixture(t *testing.T, source fs.FS, dest string) map[string]deploymentCase {
	t.Helper()
	raw, err := fs.ReadFile(source, "cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]deploymentCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("cases.json has no deployment cases")
	}
	projects := make(map[string]bool)
	for name, c := range cases {
		entry := c.sourcePath()
		project, _, nested := strings.Cut(entry, "/")
		if !nested || !fs.ValidPath(entry) || !filepath.IsLocal(name) || filepath.Base(name) != name ||
			c.Runtime == "" || c.ExpectedHandler == "" {
			t.Fatalf("invalid Lambda case %q: %+v", name, c)
		}
		projects[project] = true
	}
	if err := os.CopyFS(dest, fixtureFS{source, projects}); err != nil {
		t.Fatal(err)
	}
	for name, c := range cases {
		if file, err := os.Stat(filepath.Join(dest, c.sourcePath())); err != nil || !file.Mode().IsRegular() {
			t.Fatalf("%s: missing fixture source %s", name, c.sourcePath())
		}
	}
	return cases
}

func TestCopyFixture(t *testing.T) {
	source := fstest.MapFS{
		"cases.json": {Data: []byte(`{
			"Example":{"handler":"./example/main.go","runtime":"provided.al2023","expected_handler":"bootstrap"},
			"Explicit":{"handler":"./java/Messages.java>>example.Messages::list","runtime":"java21","expected_handler":"example.Messages::list"}
		}`)},
		"main.tf":                       {},
		"example/go.mod":                {Data: []byte("module example\n")},
		"example/main.go":               {Data: []byte("package main\n")},
		"example/.config/settings":      {},
		"example/node_modules/local.js": {},
		"example/target/local":          {},
		"java/Messages.java":            {},
		"other/main.go":                 {},
	}
	root := t.TempDir()
	copyFixture(t, source, root)
	// Compare the files we stage. Windows can report different modification
	// times for the same directory through ReadDir and Stat.
	for _, name := range []string{"cases.json", "main.tf", "example/go.mod", "example/main.go", "example/.config/settings", "java/Messages.java"} {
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
	for _, c := range copyFixture(t, os.DirFS("."), t.TempDir()) {
		project, _, _ := strings.Cut(c.sourcePath(), "/")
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
