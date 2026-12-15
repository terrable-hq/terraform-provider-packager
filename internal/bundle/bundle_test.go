package bundle

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildUsesTerrableBuildDirectoryByDefault(t *testing.T) {
	workingDirectory := t.TempDir()
	entrypoint := filepath.Join(workingDirectory, "src", "handler.ts")
	if err := os.MkdirAll(filepath.Dir(entrypoint), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entrypoint, []byte("export const handler = () => 'ok'"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Build(context.Background(), Request{TargetRuntime: "nodejs24.x",
		Name:             "hello",
		Entrypoint:       "src/handler.ts",
		WorkingDirectory: workingDirectory,
	})
	if err != nil {
		t.Fatalf("Build returned an error: %v", err)
	}

	expectedArtifact := filepath.Join(workingDirectory, ".terrable", "build", digest(t, result), "hello.zip")
	if result.ArtifactPath != expectedArtifact {
		t.Fatalf("artifact path = %q, want %q", result.ArtifactPath, expectedArtifact)
	}
	if result.Base64SHA256 == "" {
		t.Fatal("expected a base64 SHA-256 hash")
	}

	archive, err := zip.OpenReader(result.ArtifactPath)
	if err != nil {
		t.Fatalf("open artifact: %v", err)
	}
	defer archive.Close()
	if len(archive.File) != 1 || archive.File[0].Name != "index.js" {
		t.Fatalf("archive entries = %#v, want one index.js entry", archive.File)
	}
}

func TestBuildUsesConfiguredOutputDirectory(t *testing.T) {
	workingDirectory := t.TempDir()
	entrypoint := filepath.Join(workingDirectory, "handler.ts")
	if err := os.WriteFile(entrypoint, []byte("export const handler = () => 'ok'"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Build(context.Background(), Request{TargetRuntime: "nodejs24.x",
		Name:             "custom",
		Entrypoint:       "handler.ts",
		WorkingDirectory: workingDirectory,
		OutputDirectory:  "artifacts/lambda",
	})
	if err != nil {
		t.Fatalf("Build returned an error: %v", err)
	}

	expectedArtifact := filepath.Join(workingDirectory, "artifacts", "lambda", digest(t, result), "custom.zip")
	if result.ArtifactPath != expectedArtifact {
		t.Fatalf("artifact path = %q, want %q", result.ArtifactPath, expectedArtifact)
	}
}

func TestBuildProducesDeterministicArchive(t *testing.T) {
	workingDirectory := t.TempDir()
	entrypoint := filepath.Join(workingDirectory, "handler.ts")
	if err := os.WriteFile(entrypoint, []byte("export const handler = () => 'ok'"), 0o644); err != nil {
		t.Fatal(err)
	}

	request := Request{TargetRuntime: "nodejs24.x",
		Name:             "deterministic",
		Entrypoint:       entrypoint,
		WorkingDirectory: workingDirectory,
	}
	first, err := Build(context.Background(), request)
	if err != nil {
		t.Fatalf("first Build returned an error: %v", err)
	}
	firstBytes, err := os.ReadFile(first.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}

	second, err := Build(context.Background(), request)
	if err != nil {
		t.Fatalf("second Build returned an error: %v", err)
	}
	secondBytes, err := os.ReadFile(second.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}

	if string(firstBytes) != string(secondBytes) {
		t.Fatal("repeated builds produced different archive bytes")
	}
	if first.Base64SHA256 != second.Base64SHA256 {
		t.Fatalf("archive hashes differ: %q != %q", first.Base64SHA256, second.Base64SHA256)
	}
}

func TestBuildRejectsInvalidArtifactName(t *testing.T) {
	_, err := Build(context.Background(), Request{TargetRuntime: "nodejs24.x",
		Name:       "../outside",
		Entrypoint: "handler.ts",
	})
	if err == nil {
		t.Fatal("Build returned no error for an invalid artifact name")
	}
}

func digest(t *testing.T, r Result) string {
	t.Helper()
	data, err := os.ReadFile(r.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func TestArchiveContract(t *testing.T) {
	root := t.TempDir()
	a := File{Path: "a", Data: []byte("first"), Mode: 0644}
	b := File{Path: "lib/b", Data: []byte("second"), Mode: 0755}
	first, err := writeArchive(t.Context(), root, "fixture", []File{b, a})
	if err != nil {
		t.Fatal(err)
	}
	again, err := writeArchive(t.Context(), root, "fixture", []File{a, b})
	if err != nil || first != again {
		t.Fatalf("order changed archive: %v %v %v", first, again, err)
	}
	z, err := zip.OpenReader(first.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 || z.File[0].Name != "a" || z.File[1].Name != "lib/b" || z.File[1].Mode() != 0755 {
		t.Fatal("incorrect order, paths or permissions")
	}
	for _, name := range []string{"a", "a/b", "../escape", "/root", "x\\y", "C:/data", "."} {
		if _, err := writeArchive(t.Context(), root, "fixture", []File{a, {Path: name, Mode: 0644}}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestSupportedPairs(t *testing.T) {
	for _, b := range builders {
		for _, runtime := range b.targets {
			for _, ext := range b.extensions {
				if _, err := selectBuilder(runtime, ext); err != nil {
					t.Error(err)
				}
			}
		}
	}
	for _, pair := range [][2]string{{"", ".js"}, {"provided.al2023", ".js"}, {"nodejs24.x", ".rs"}, {"nodejs24.x", ".unknown"}, {"nodejs99.x", ".ts"}} {
		if _, err := selectBuilder(pair[0], pair[1]); err == nil {
			t.Error("unexpected match", pair)
		}
	}
}
