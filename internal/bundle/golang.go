package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Let Go discover the module and workspace from the source directory. Both
// commands must select the same package files under Lambda's build constraints.
func buildGo(ctx context.Context, r Request) ([]File, error) {
	dir := filepath.Dir(r.Entrypoint)
	env := []string{"GO111MODULE=on", "GOOS=linux", "GOARCH=amd64", "GOAMD64=v1", "CGO_ENABLED=0"}
	const tags = "-tags=lambda.norpc"
	data, err := runTool(ctx, dir, env, "go", "list", "-json=Name,Module,GoFiles", "-buildvcs=false", tags, ".")
	if err != nil {
		return nil, fmt.Errorf("inspect Go package for Linux amd64 with CGO_ENABLED=0: %w", err)
	}
	var pkg struct {
		Name    string
		Module  *struct{ Main bool }
		GoFiles []string
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("decode go list output: %w", err)
	}
	if pkg.Module == nil || !pkg.Module.Main {
		return nil, fmt.Errorf("Go entrypoint %q must belong to a local module with a go.mod file", r.Entrypoint)
	}
	if pkg.Name != "main" {
		return nil, fmt.Errorf("Go entrypoint %q must belong to package main, found %q", r.Entrypoint, pkg.Name)
	}
	if !slices.Contains(pkg.GoFiles, filepath.Base(r.Entrypoint)) {
		return nil, fmt.Errorf("Go entrypoint %q is excluded from the Linux amd64 build with CGO_ENABLED=0", r.Entrypoint)
	}

	// Build the whole package, including sibling files. Keep this executable
	// private to the build and omit machine paths and repository metadata.
	stage, err := os.MkdirTemp("", "packager-go-*")
	if err != nil {
		return nil, fmt.Errorf("create Go build directory: %w", err)
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(stage, "bootstrap")
	if _, err := runTool(ctx, dir, env, "go", "build", "-trimpath", "-buildvcs=false", tags, "-o", path, "."); err != nil {
		return nil, fmt.Errorf("build Go package for Linux amd64 with CGO_ENABLED=0: %w", err)
	}
	return bootstrap(path)
}
