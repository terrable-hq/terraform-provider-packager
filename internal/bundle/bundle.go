package bundle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const defaultOutputDirectory = ".terrable/build"

var validArtifactName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]*$")

// Request describes one Lambda artifact. Build resolves paths before calling a builder.
type Request struct {
	Include                           []string
	Session                           *Session
	Name, Entrypoint, TargetRuntime   string
	WorkingDirectory, OutputDirectory string
}

type Result struct {
	ArtifactPath string
	Base64SHA256 string
	Size         int64
}

// File is a regular file at a slash-separated path relative to the ZIP root.
type File struct {
	Path string
	Data []byte
	Mode os.FileMode
}

type builder struct {
	allowsIncludes      bool
	targets, extensions []string
	build               func(context.Context, Request) ([]File, error)
}

var builders = []builder{
	{false, []string{"nodejs22.x", "nodejs24.x", "nodejs26.x"}, []string{".js", ".ts", ".jsx", ".tsx", ".cjs", ".cts", ".mjs", ".mts"}, buildNode},
	{false, []string{"provided.al2023"}, []string{".rs"}, buildRust},
	{true, []string{"python3.11", "python3.12", "python3.13", "python3.14", "python3.15"}, []string{".py"}, buildPython},
	{false, []string{"java21", "java25"}, []string{".java"}, buildJava},
	{false, []string{"dotnet10"}, []string{".cs", ".csproj"}, buildDotnet},
	{true, []string{"ruby3.3", "ruby3.4", "ruby4.0"}, []string{".rb"}, buildRuby},
	{false, []string{"provided.al2023"}, []string{".go"}, buildGo},
}

func selectBuilder(target, extension string) (builder, error) {
	var selected builder
	if target == "" {
		return builder{}, errors.New("target_runtime is required")
	}
	for _, b := range builders {
		if !slices.Contains(b.targets, target) || !slices.Contains(b.extensions, extension) {
			continue
		}
		if selected.build != nil {
			return builder{}, fmt.Errorf("ambiguous builders for %s and %s", target, extension)
		}
		selected = b
	}
	if selected.build == nil {
		return builder{}, fmt.Errorf("unsupported target_runtime %q for entrypoint extension %q", target, extension)
	}
	return selected, nil
}

// The caller already matched a supported runtime. This is the language version,
// not a version inferred from project metadata or the host.
func runtimeVersion(target string) string {
	return strings.TrimSuffix(strings.TrimLeft(target, "abcdefghijklmnopqrstuvwxyz"), ".x")
}

func resolve(dir, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(dir, name)
}

func Build(ctx context.Context, r Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !validArtifactName.MatchString(r.Name) {
		return Result{}, fmt.Errorf("invalid artifact name %q", r.Name)
	}
	if r.Entrypoint == "" {
		return Result{}, errors.New("entrypoint is required")
	}
	b, err := selectBuilder(r.TargetRuntime, filepath.Ext(r.Entrypoint))
	if err != nil {
		return Result{}, err
	}
	if len(r.Include) > 0 && !b.allowsIncludes {
		return Result{}, fmt.Errorf("include is unsupported for %s", r.TargetRuntime)
	}
	r.WorkingDirectory, err = filepath.Abs(r.WorkingDirectory)
	if err != nil {
		return Result{}, fmt.Errorf("resolve working directory: %w", err)
	}
	r.Entrypoint = resolve(r.WorkingDirectory, r.Entrypoint)
	info, err := os.Stat(r.Entrypoint)
	if err != nil {
		return Result{}, fmt.Errorf("inspect entrypoint: %w", err)
	}
	if !info.Mode().IsRegular() {
		return Result{}, fmt.Errorf("entrypoint %q is not a regular file", r.Entrypoint)
	}
	if r.OutputDirectory == "" {
		r.OutputDirectory = defaultOutputDirectory
	}
	r.OutputDirectory = resolve(r.WorkingDirectory, r.OutputDirectory)
	if err := os.MkdirAll(r.OutputDirectory, 0755); err != nil {
		return Result{}, err
	}
	files, err := b.build(ctx, r)
	if err != nil {
		return Result{}, fmt.Errorf("bundle %q for %s: %w", r.Entrypoint, r.TargetRuntime, err)
	}
	return writeArchive(ctx, r.OutputDirectory, r.Name, files)
}
