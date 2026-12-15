package bundle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

const rustTarget = "x86_64-unknown-linux-musl"

type cargoBinary struct {
	manifest    string
	packageName string
	name        string
}

func buildRust(ctx context.Context, r Request) ([]File, error) {
	entrypoint, outputDirectory := r.Entrypoint, r.OutputDirectory
	// Cargo finds the containing package and workspace from the source directory.
	metadata, err := cargo(ctx, filepath.Dir(entrypoint), "metadata", "--format-version=1", "--no-deps")
	if err != nil {
		return nil, err
	}
	bin, err := findCargoBinary(metadata, entrypoint)
	if err != nil {
		return nil, err
	}

	// Share dependency builds between handlers in one package. Different
	// packages can build binaries with identical names in parallel.
	key := sha256.Sum256([]byte(bin.manifest))
	targetDir := filepath.Join(outputDirectory, ".cargo", fmt.Sprintf("%x", key[:12]))
	// Cargo gives an exact target linker from the project or environment
	// precedence over a cfg match. Otherwise use Rust's cross-platform linker.
	const fallbackLinker = `target.'cfg(all(target_arch = "x86_64", target_os = "linux", target_env = "musl"))'.linker = "rust-lld"`
	_, err = cargo(ctx, filepath.Dir(bin.manifest), "build", "--release",
		"--manifest-path", bin.manifest, "--package", bin.packageName, "--bin", bin.name,
		"--target", rustTarget, "--target-dir", targetDir, "--config", fallbackLinker)
	if err != nil {
		return nil, err
	}

	path := filepath.Join(targetDir, rustTarget, "release", bin.name)
	return bootstrap(path)
}

// Match Cargo's actual source path, including explicit [[bin]] targets whose
// names differ from their filenames. A regular Rust module is not a binary.
func findCargoBinary(metadata []byte, entrypoint string) (cargoBinary, error) {
	var workspace struct {
		Packages []struct {
			Name     string `json:"name"`
			Manifest string `json:"manifest_path"`
			Targets  []struct {
				Kind   []string `json:"kind"`
				Name   string   `json:"name"`
				Source string   `json:"src_path"`
			} `json:"targets"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(metadata, &workspace); err != nil {
		return cargoBinary{}, fmt.Errorf("parse cargo metadata: %w", err)
	}
	source, err := os.Stat(entrypoint)
	if err != nil {
		return cargoBinary{}, err
	}
	var match cargoBinary
	for _, pkg := range workspace.Packages {
		for _, target := range pkg.Targets {
			if !slices.Contains(target.Kind, "bin") {
				continue
			}
			info, err := os.Stat(target.Source)
			if err != nil || !os.SameFile(source, info) {
				continue
			}
			if match.name != "" {
				return cargoBinary{}, fmt.Errorf("source belongs to multiple Cargo binaries: %q and %q", match.name, target.Name)
			}
			match = cargoBinary{manifest: pkg.Manifest, packageName: pkg.Name, name: target.Name}
		}
	}
	if match.name == "" {
		return cargoBinary{}, errors.New("expected a Cargo binary entrypoint such as src/bin/handler.rs, src/main.rs or a [[bin]] path in Cargo.toml")
	}
	return match, nil
}

func cargo(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, err := runTool(ctx, dir, nil, "cargo", args...)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("Rust handlers require cargo on PATH and the %s target (rustup target add %s)", rustTarget, rustTarget)
	}
	return out, err
}
