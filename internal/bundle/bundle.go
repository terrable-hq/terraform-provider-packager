package bundle

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const defaultOutputDirectory = ".terrable/build"

var validArtifactName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Request describes one Lambda artifact build.
type Request struct {
	Name             string
	Entrypoint       string
	WorkingDirectory string
	OutputDirectory  string
}

// A Lambda ZIP contains one file. Its deployment settings travel with the
// contents so the caller does not need to infer them from the source again.
type payload struct {
	content io.ReadCloser
	name    string
	mode    os.FileMode
	runtime string
	handler string
}

// Result contains the deployable artifact and the hash expected by
// aws_lambda_function.source_code_hash.
type Result struct {
	ArtifactPath string
	Base64SHA256 string
	Size         int64
	Runtime      string
	Handler      string
}

// Build bundles one entrypoint and writes a deterministic ZIP artifact.
func Build(ctx context.Context, request Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !validArtifactName.MatchString(request.Name) {
		return Result{}, fmt.Errorf("artifact name %q must contain only letters, numbers, dots, underscores, or hyphens", request.Name)
	}
	if request.Entrypoint == "" {
		return Result{}, errors.New("entrypoint is required")
	}

	workingDirectory := request.WorkingDirectory
	if workingDirectory == "" {
		workingDirectory = "."
	}
	workingDirectory, err := filepath.Abs(workingDirectory)
	if err != nil {
		return Result{}, fmt.Errorf("resolve working directory: %w", err)
	}

	entrypoint := request.Entrypoint
	if !filepath.IsAbs(entrypoint) {
		entrypoint = filepath.Join(workingDirectory, entrypoint)
	}
	entrypoint, err = filepath.Abs(entrypoint)
	if err != nil {
		return Result{}, fmt.Errorf("resolve entrypoint: %w", err)
	}
	entrypointInfo, err := os.Stat(entrypoint)
	if err != nil {
		return Result{}, fmt.Errorf("inspect entrypoint %q: %w", entrypoint, err)
	}
	if !entrypointInfo.Mode().IsRegular() {
		return Result{}, fmt.Errorf("entrypoint %q is not a regular file", entrypoint)
	}

	outputDirectory := request.OutputDirectory
	if outputDirectory == "" {
		outputDirectory = defaultOutputDirectory
	}
	if !filepath.IsAbs(outputDirectory) {
		outputDirectory = filepath.Join(workingDirectory, outputDirectory)
	}
	outputDirectory, err = filepath.Abs(outputDirectory)
	if err != nil {
		return Result{}, fmt.Errorf("resolve output directory: %w", err)
	}
	if err := os.MkdirAll(outputDirectory, 0o755); err != nil {
		return Result{}, fmt.Errorf("create output directory %q: %w", outputDirectory, err)
	}

	var file payload
	if filepath.Ext(entrypoint) == ".rs" {
		file, err = buildRust(ctx, entrypoint, outputDirectory)
	} else {
		file, err = buildNode(ctx, entrypoint, workingDirectory, outputDirectory)
	}
	if err != nil {
		return Result{}, fmt.Errorf("bundle %q: %w", entrypoint, err)
	}
	defer file.content.Close()

	artifactPath := filepath.Join(outputDirectory, request.Name+".zip")
	return writeDeterministicArchive(ctx, file, artifactPath)
}

func writeDeterministicArchive(ctx context.Context, file payload, artifactPath string) (Result, error) {
	temporaryArtifact, err := os.CreateTemp(filepath.Dir(artifactPath), ".packager-artifact-*.zip")
	if err != nil {
		return Result{}, fmt.Errorf("create temporary artifact: %w", err)
	}
	temporaryPath := temporaryArtifact.Name()
	defer os.Remove(temporaryPath)
	defer temporaryArtifact.Close()

	// Compute the deployment hash while compressing, before publishing the ZIP.
	hash := sha256.New()
	archiveWriter := zip.NewWriter(io.MultiWriter(temporaryArtifact, hash))
	header := &zip.FileHeader{Name: file.name, Method: zip.Deflate}
	header.SetMode(file.mode)
	header.Modified = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)
	entryWriter, err := archiveWriter.CreateHeader(header)
	if err != nil {
		return Result{}, fmt.Errorf("create archive entry: %w", err)
	}
	if _, err := io.Copy(entryWriter, file.content); err != nil {
		return Result{}, fmt.Errorf("write archive entry: %w", err)
	}
	if err := archiveWriter.Close(); err != nil {
		return Result{}, fmt.Errorf("finish archive: %w", err)
	}
	info, err := temporaryArtifact.Stat()
	if err != nil {
		return Result{}, fmt.Errorf("inspect artifact: %w", err)
	}
	if err := temporaryArtifact.Close(); err != nil {
		return Result{}, fmt.Errorf("close artifact: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := os.Rename(temporaryPath, artifactPath); err != nil {
		return Result{}, fmt.Errorf("replace artifact %q: %w", artifactPath, err)
	}
	return Result{
		ArtifactPath: artifactPath,
		Base64SHA256: base64.StdEncoding.EncodeToString(hash.Sum(nil)),
		Size:         info.Size(),
		Runtime:      file.runtime,
		Handler:      file.handler,
	}, nil
}
