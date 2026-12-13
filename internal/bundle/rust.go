package bundle

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const rustTarget = "x86_64-unknown-linux-musl"

type cargoBinary struct {
	manifest    string
	packageName string
	name        string
}

func buildRust(ctx context.Context, entrypoint, outputDirectory string) (payload, error) {
	// Cargo finds the containing package and workspace from the source directory.
	metadata, err := cargo(ctx, filepath.Dir(entrypoint), "metadata", "--format-version=1", "--no-deps")
	if err != nil {
		return payload{}, err
	}
	bin, err := findCargoBinary(metadata, entrypoint)
	if err != nil {
		return payload{}, err
	}

	// Share dependency builds between handlers in one package. Different
	// packages can build binaries with identical names in parallel.
	key := sha256.Sum256([]byte(bin.manifest))
	targetDir := filepath.Join(outputDirectory, ".cargo", fmt.Sprintf("%x", key[:12]))
	_, err = cargo(ctx, filepath.Dir(bin.manifest), "build", "--release",
		"--manifest-path", bin.manifest, "--package", bin.packageName, "--bin", bin.name,
		"--target", rustTarget, "--target-dir", targetDir)
	if err != nil {
		return payload{}, err
	}

	path := filepath.Join(targetDir, rustTarget, "release", bin.name)
	file, err := os.Open(path)
	if err != nil {
		return payload{}, fmt.Errorf("open Cargo binary: %w", err)
	}
	if err := validateBootstrap(file); err != nil {
		file.Close()
		return payload{}, fmt.Errorf("invalid Cargo binary %q: %w", path, err)
	}
	return payload{
		content: file,
		name:    "bootstrap",
		mode:    0o755,
		runtime: "provided.al2023",
		handler: "bootstrap",
	}, nil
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
	cmd := exec.CommandContext(ctx, "cargo", args...)
	cmd.Dir = dir
	// A cancelled build script may still hold Cargo's output pipes open.
	cmd.WaitDelay = 2 * time.Second
	// Use Rust's bundled linker even when the host compiler targets macOS
	// or Windows. Allow projects with native dependencies to supply their own.
	const linker = "CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER"
	if os.Getenv(linker) == "" {
		cmd.Env = append(cmd.Environ(), linker+"=rust-lld")
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("Rust handlers require cargo on PATH and the %s target (rustup target add %s)", rustTarget, rustTarget)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("cargo %s: %w\n%s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
	}
	if err != nil {
		return nil, fmt.Errorf("cargo %s: %w", args[0], err)
	}
	return out, nil
}

func validateBootstrap(file *os.File) error {
	binary, err := elf.NewFile(file)
	if err != nil {
		return fmt.Errorf("expected a Linux ELF executable: %w", err)
	}
	if binary.Machine != elf.EM_X86_64 || binary.Class != elf.ELFCLASS64 || (binary.Type != elf.ET_EXEC && binary.Type != elf.ET_DYN) {
		return errors.New("expected an x86_64 Linux executable")
	}
	for _, prog := range binary.Progs {
		if prog.Type == elf.PT_INTERP {
			return errors.New("Lambda bootstrap requires a statically linked musl binary, check Rust linker flags")
		}
	}
	return nil
}
