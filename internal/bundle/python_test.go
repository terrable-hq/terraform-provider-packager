package bundle

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func scriptRequest(t *testing.T, entrypoint, runtime string) Request {
	t.Helper()
	root := t.TempDir()
	return Request{Name: "test", WorkingDirectory: root, Entrypoint: filepath.Join(root, entrypoint), OutputDirectory: t.TempDir(), TargetRuntime: runtime}
}

func scriptContents(t *testing.T, files []File, path string) []byte {
	t.Helper()
	for _, file := range files {
		if file.Path == path {
			return file.Data
		}
	}
	t.Fatalf("missing script package file %q", path)
	return nil
}

func TestPythonExplicitFiles(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	req := scriptRequest(t, "api/orders.py", "python3.13")
	req.Include = []string{"lib/totals.py", "templates/invoice.json"}
	root := req.WorkingDirectory
	writeSource(t, root, "requirements.txt", "unrelated-development-package")
	writeSource(t, root, "api/pyproject.toml", "[tool.ruff]\nline-length=96")
	writeSource(t, root, "api/orders.py", "from lib.totals import total")
	writeSource(t, root, "api/lib/totals.py", "total = 1")
	writeSource(t, root, "api/templates/invoice.json", "{}")
	writeSource(t, root, "api/.env", "secret")
	writeSource(t, root, "api/terraform.tfstate", "secret")
	build := func() []File {
		t.Helper()
		files, err := buildPython(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 3 {
			t.Fatalf("got %d files, want only handler and two includes", len(files))
		}
		for _, path := range []string{"orders.py", "lib/totals.py", "templates/invoice.json"} {
			scriptContents(t, files, path)
		}
		return files
	}
	first := build()
	writeSource(t, root, "api/admin.py", "changed")
	if !reflect.DeepEqual(first, build()) {
		t.Fatal("unrelated file affected package")
	}
	writeSource(t, root, "api/lib/totals.py", "total = 2")
	if reflect.DeepEqual(first, build()) {
		t.Fatal("included helper change did not affect package")
	}
}

func TestPythonRejectInvalidIncludes(t *testing.T) {
	req := scriptRequest(t, "api/orders.py", "python3.13")
	writeSource(t, req.WorkingDirectory, "api/orders.py", "pass")
	writeSource(t, req.WorkingDirectory, "secret", "outside")
	for _, path := range []string{"../secret", "missing", ".", "/absolute", "C:/absolute", `..\secret`} {
		req.Include = []string{path}
		if _, err := buildPython(t.Context(), req); err == nil {
			t.Errorf("accepted invalid include %s", path)
		}
	}
	if err := os.Symlink(filepath.Join(req.WorkingDirectory, "secret"), filepath.Join(req.WorkingDirectory, "api/link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	req.Include = []string{"link"}
	if _, err := buildPython(t.Context(), req); err == nil {
		t.Fatal("included symlink escaping handler directory")
	}
}

const inlineScript = "# /// script\n# requires-python = '>=3.12'\n# dependencies = ['idna==3.10']\n# ///\n"

func TestPythonConflictsBeforeRestore(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	req := scriptRequest(t, "orders.py", "python3.13")
	writeSource(t, req.WorkingDirectory, "orders.py", inlineScript)
	writeSource(t, req.WorkingDirectory, "requirements.txt", "idna==3.10")
	writeSource(t, req.WorkingDirectory, "pyproject.toml", "[project]\nname='shop'\nversion='1.0'\ndependencies=['idna==3.10']")
	_, err := buildPython(t.Context(), req)
	for _, want := range []string{"multiple", "orders.py", "requirements.txt", "pyproject.toml"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected conflict naming %s, got %v", want, err)
		}
	}
}

func TestPythonIntegrationLinuxWheels(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to resolve Linux wheels")
	}
	req := scriptRequest(t, "messages.py", "python3.13")
	req.Include = []string{"lib/formatting.py"}
	if err := os.CopyFS(req.WorkingDirectory, os.DirFS("../../tests/lambda/python")); err != nil {
		t.Fatal(err)
	}
	files, err := buildPython(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	elf := scriptContents(t, files, "orjson/orjson.cpython-313-x86_64-linux-gnu.so")
	if !bytes.HasPrefix(elf, []byte("\x7fELF")) {
		t.Fatal("expected Linux ELF extension")
	}
	scriptContents(t, files, "toolz/__init__.py")
	again, err := buildPython(t.Context(), req)
	if err != nil || !reflect.DeepEqual(files, again) {
		t.Fatalf("repeated wheel build differs: %v", err)
	}
	req.TargetRuntime = "python3.12"
	files, err = buildPython(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	scriptContents(t, files, "orjson/orjson.cpython-312-x86_64-linux-gnu.so")
}

func TestPythonIntegrationLockedDependencies(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to check uv locks")
	}
	req := scriptRequest(t, "orders.py", "python3.13")
	root := req.WorkingDirectory
	for _, script := range []string{"orders.py", "admin.py"} {
		body := inlineScript
		if script == "admin.py" {
			body = strings.Replace(body, "idna==3.10", "toolz==1.0.0", 1)
		}
		writeSource(t, root, script, body)
		if _, err := runTool(t.Context(), root, nil, "uv", "lock", "--script", script, "--python", "3.13"); err != nil {
			t.Fatal(err)
		}
		req.Entrypoint = filepath.Join(root, script)
		files, err := buildPython(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		want, other := "idna", "toolz"
		if script == "admin.py" {
			want, other = other, want
		}
		scriptContents(t, files, want+"/__init__.py")
		for _, file := range files {
			if strings.HasPrefix(file.Path, other+"/") {
				t.Fatalf("%s contains %s from another script", script, other)
			}
		}
	}
	writeSource(t, root, "admin.py", inlineScript)
	if _, err := buildPython(t.Context(), req); err == nil || !strings.Contains(err.Error(), "admin.py.lock") {
		t.Fatalf("expected stale script lock diagnostic, got %v", err)
	}

	writeSource(t, root, "pyproject.toml", "[tool.uv.workspace]\nmembers=['api']")
	writeSource(t, root, "api/pyproject.toml", "[project]\nname='shop'\nversion='1.0'\nrequires-python='>=3.12'\ndependencies=['idna==3.10']")
	writeSource(t, root, "api/src/invoice.py", "import idna")
	req.Entrypoint = filepath.Join(root, "api/src/invoice.py")
	if _, err := runTool(t.Context(), root, nil, "uv", "lock", "--python", "3.13"); err != nil {
		t.Fatal(err)
	}
	files, err := buildPython(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	scriptContents(t, files, "idna/__init__.py")
	writeSource(t, root, "api/pyproject.toml", "[project]\nname='shop'\nversion='1.0'\nrequires-python='>=3.12'\ndependencies=[]")
	if _, err := buildPython(t.Context(), req); err == nil || !strings.Contains(err.Error(), "uv.lock") {
		t.Fatalf("expected stale project lock diagnostic, got %v", err)
	}
}
