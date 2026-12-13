package bundle

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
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

	result, err := Build(context.Background(), Request{
		Name:             "hello",
		Entrypoint:       "src/handler.ts",
		WorkingDirectory: workingDirectory,
	})
	if err != nil {
		t.Fatalf("Build returned an error: %v", err)
	}

	expectedArtifact := filepath.Join(workingDirectory, ".terrable", "build", "hello.zip")
	if result.ArtifactPath != expectedArtifact {
		t.Fatalf("artifact path = %q, want %q", result.ArtifactPath, expectedArtifact)
	}
	if result.Runtime != "nodejs24.x" || result.Handler != "index.handler" {
		t.Fatalf("unexpected Node deployment settings: %+v", result)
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

	result, err := Build(context.Background(), Request{
		Name:             "custom",
		Entrypoint:       "handler.ts",
		WorkingDirectory: workingDirectory,
		OutputDirectory:  "artifacts/lambda",
	})
	if err != nil {
		t.Fatalf("Build returned an error: %v", err)
	}

	expectedArtifact := filepath.Join(workingDirectory, "artifacts", "lambda", "custom.zip")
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

	request := Request{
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
	_, err := Build(context.Background(), Request{
		Name:       "../outside",
		Entrypoint: "handler.ts",
	})
	if err == nil {
		t.Fatal("Build returned no error for an invalid artifact name")
	}
}

func TestArchiveReadFailurePreservesPreviousArtifact(t *testing.T) {
	dir := t.TempDir()
	writeSource(t, dir, "handler.zip", "previous artifact")
	path := filepath.Join(dir, "handler.zip")
	failure := errors.New("binary read failed")
	_, err := writeDeterministicArchive(t.Context(), payload{
		name: "bootstrap", mode: 0o755, content: io.NopCloser(iotest.ErrReader(failure)),
	}, path)
	if !errors.Is(err, failure) {
		t.Fatalf("expected binary read error, got %v", err)
	}
	if contents, err := os.ReadFile(path); err != nil || string(contents) != "previous artifact" {
		t.Fatalf("previous artifact changed: %q, %v", contents, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files after failed write: %v, %v", entries, err)
	}
}
