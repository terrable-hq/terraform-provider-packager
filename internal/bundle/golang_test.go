package bundle

import (
	"archive/zip"
	"os"
	"strings"
	"testing"
)

func TestGoRequiresToolchain(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	writeSource(t, root, "main.go", "package main\nfunc main() {}\n")
	_, err := Build(t.Context(), Request{
		Name: "handler", TargetRuntime: "provided.al2023", Entrypoint: "main.go", WorkingDirectory: root,
	})
	if err == nil || !strings.Contains(err.Error(), "go") {
		t.Fatalf("expected a missing Go toolchain error, got %v", err)
	}
}

func TestGoIntegrationWorkspace(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to cross-compile a Go workspace")
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "auto")
	root := t.TempDir()
	writeSource(t, root, "go.work", "go 1.22.0\nuse (\n ./api\n ./shared\n)\n")
	writeSource(t, root, "shared/go.mod", "module example.com/shared\ngo 1.22.0\n")
	writeSource(t, root, "shared/text.go", `package shared; const Text = "first"`)
	writeSource(t, root, "api/go.mod", "module example.com/api\ngo 1.22.0\n")
	writeSource(t, root, "api/cmd/main.go", `package main; func main() { println(message()) }`)
	writeSource(t, root, "api/cmd/message.go", `package main; import "example.com/shared"; func message() string { return shared.Text }`)
	writeSource(t, root, "api/cmd/platform_windows.go", `package main; var _ = wrongPlatform`)

	r := Request{
		Name: "handler", TargetRuntime: "provided.al2023", Entrypoint: "api/cmd/main.go", WorkingDirectory: root,
	}
	build := func() Result {
		t.Helper()
		result, err := Build(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := build()
	archive, err := zip.OpenReader(first.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	if len(archive.File) != 1 || archive.File[0].Name != "bootstrap" || archive.File[0].Mode() != 0o755 {
		t.Fatal("expected only an executable bootstrap at the ZIP root")
	}
	if repeat := build(); repeat != first {
		t.Fatalf("unchanged package produced a different artifact: %+v != %+v", repeat, first)
	}

	writeSource(t, root, "api/cmd/message.go", `package main; import "example.com/shared"; func message() string { return shared.Text + "!" }`)
	second := build()
	if second.Base64SHA256 == first.Base64SHA256 {
		t.Fatal("a sibling edit did not change the ZIP hash")
	}
	writeSource(t, root, "shared/text.go", `package shared; const Text = "second"`)
	if build().Base64SHA256 == second.Base64SHA256 {
		t.Fatal("a workspace dependency edit did not change the ZIP hash")
	}
}

func TestGoIntegrationRejectsInvalidEntrypoints(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to check Go package selection")
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "auto")
	root := t.TempDir()
	writeSource(t, root, "go.mod", "module example.com/api\ngo 1.22.0\n")
	writeSource(t, root, "main.go", "package main\nfunc main() {}\n")
	writeSource(t, root, "other_windows.go", "package main\n")
	writeSource(t, root, "handler_test.go", "package main\n")
	writeSource(t, root, "lib/helper.go", "package lib\n")
	writeSource(t, root, "native/main.go", `package main; import _ "example.com/api/driver"; func main() {}`)
	writeSource(t, root, "driver/driver.go", "package driver\nimport \"C\"\n")
	for _, test := range []struct{ entrypoint, want string }{
		{"other_windows.go", "excluded from the Linux amd64 build"},
		{"handler_test.go", "excluded from the Linux amd64 build"},
		{"lib/helper.go", "must belong to package main"},
		{"native/main.go", "CGO_ENABLED=0"},
	} {
		t.Run(test.entrypoint, func(t *testing.T) {
			_, err := Build(t.Context(), Request{
				Name: "handler", TargetRuntime: "provided.al2023", Entrypoint: test.entrypoint, WorkingDirectory: root,
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("wanted %q error, got %v", test.want, err)
			}
		})
	}
}
