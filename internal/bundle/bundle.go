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

// Request describes one Lambda artifact. Entrypoint accepts the Terraform
// handler expression. Builders receive only the resolved source path.
type Request struct {
	Include                           []string
	Session                           *Session
	Name, Entrypoint, TargetRuntime   string
	WorkingDirectory, OutputDirectory string
}

type Result struct {
	ResolvedHandler string
	ArtifactPath    string
	Base64SHA256    string
	Size            int64
}

// File is a regular file at a slash-separated path relative to the ZIP root.
type File struct {
	Path string
	Data []byte
	Mode os.FileMode
}

type builder struct {
	targets, extensions []string
	allowsIncludes      bool
	allowsOverride      bool
	defaultHandler      func(Request, []File) (string, error)
	build               func(context.Context, Request) ([]File, error)
}

var builders = []builder{
	{
		targets:    []string{"nodejs22.x", "nodejs24.x", "nodejs26.x"},
		extensions: []string{".js", ".ts", ".jsx", ".tsx", ".cjs", ".cts", ".mjs", ".mts"},
		build:      buildNode, defaultHandler: fixedHandler("index.handler"), allowsOverride: true,
	},
	{
		targets: []string{"provided.al2023"}, extensions: []string{".rs"},
		build: buildRust, defaultHandler: fixedHandler("bootstrap"),
	},
	{
		targets: []string{"python3.11", "python3.12", "python3.13", "python3.14", "python3.15"}, extensions: []string{".py"},
		build: buildPython, defaultHandler: scriptHandler, allowsIncludes: true, allowsOverride: true,
	},
	{
		targets: []string{"java21", "java25"}, extensions: []string{".java"},
		build: buildJava, defaultHandler: defaultJavaHandler, allowsOverride: true,
	},
	{
		targets: []string{"dotnet10"}, extensions: []string{".cs"},
		build: buildDotnet, defaultHandler: defaultDotnetHandler,
	},
	{
		targets: []string{"dotnet10"}, extensions: []string{".csproj"},
		build: buildDotnet, defaultHandler: defaultDotnetHandler, allowsOverride: true,
	},
	{
		targets: []string{"ruby3.3", "ruby3.4", "ruby4.0"}, extensions: []string{".rb"},
		build: buildRuby, defaultHandler: scriptHandler, allowsIncludes: true, allowsOverride: true,
	},
	{
		targets: []string{"provided.al2023"}, extensions: []string{".go"},
		build: buildGo, defaultHandler: fixedHandler("bootstrap"),
	},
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
	h, err := parseHandler(r.TargetRuntime, r.Entrypoint)
	if err != nil {
		return Result{}, err
	}
	if len(r.Include) > 0 && !h.builder.allowsIncludes {
		return Result{}, fmt.Errorf("include is unsupported for %s", r.TargetRuntime)
	}
	r.WorkingDirectory, err = filepath.Abs(r.WorkingDirectory)
	if err != nil {
		return Result{}, fmt.Errorf("resolve working directory: %w", err)
	}
	r.Entrypoint = resolve(r.WorkingDirectory, h.source)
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
	files, err := h.builder.buildFiles(ctx, r)
	if err != nil {
		return Result{}, fmt.Errorf("bundle %q for %s: %w", r.Entrypoint, r.TargetRuntime, err)
	}
	resolved := h.override
	if resolved == "" {
		resolved, err = h.builder.defaultHandler(r, files)
		if err != nil {
			return Result{}, err
		}
		if err := validateLambdaHandler(resolved); err != nil {
			return Result{}, fmt.Errorf("invalid default handler %q: %w", resolved, err)
		}
	}
	result, err := writeArchive(ctx, r.OutputDirectory, r.Name, files)
	if err != nil {
		return Result{}, err
	}
	result.ResolvedHandler = resolved
	return result, nil
}
