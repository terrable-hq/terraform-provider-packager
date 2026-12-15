package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func buildDotnet(ctx context.Context, req Request) ([]File, error) {
	stage, err := os.MkdirTemp("", "packager-dotnet-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	entry := req.Entrypoint
	if filepath.Ext(entry) == ".cs" {
		// File-based apps can inherit Directory.Build.props, Directory.Build.targets
		// and other settings. Give this app a directory containing only its source.
		data, err := os.ReadFile(entry)
		if err != nil {
			return nil, err
		}
		entry = filepath.Join(stage, filepath.Base(entry))
		if err := os.WriteFile(entry, data, 0o600); err != nil {
			return nil, err
		}
	}
	publish := filepath.Join(stage, "publish")
	framework := "net" + runtimeVersion(req.TargetRuntime) + ".0"
	// Keep project references relative to the original .csproj, with fresh
	// intermediates for every publish. NuGet resolves for Lambda Linux x64,
	// while AnyCPU keeps managed IL executable on ARM development machines.
	_, err = runTool(ctx, filepath.Dir(entry), nil, "dotnet", "publish", entry,
		"--configuration", "Release", "--framework", framework, "--runtime", "linux-x64",
		"--no-self-contained", "-p:PublishAot=false", "-p:UseAppHost=false", "-p:PlatformTarget=AnyCPU",
		"-p:GenerateRuntimeConfigurationFiles=true", "-p:DebugType=None",
		"--artifacts-path", filepath.Join(stage, "artifacts"), "--output", publish)
	if err != nil {
		return nil, err
	}
	files, err := filesFromDirectory(publish, "")
	if err != nil {
		return nil, err
	}
	if err := checkDotnetPublish(files, framework); err != nil {
		return nil, err
	}
	return files, nil
}

// Projects may override AssemblyName. Verify the published set without
// assuming that either the Terraform name or project basename is the assembly.
func checkDotnetPublish(files []File, framework string) error {
	names := make(map[string]bool, len(files))
	for _, file := range files {
		names[file.Path] = true
	}
	for _, file := range files {
		stem, ok := strings.CutSuffix(file.Path, ".runtimeconfig.json")
		if !ok || strings.Contains(stem, "/") || !names[stem+".deps.json"] || !names[stem+".dll"] {
			continue
		}
		var config struct {
			RuntimeOptions struct{ TFM string }
		}
		if err := json.Unmarshal(file.Data, &config); err != nil {
			return fmt.Errorf("read %q: %w", file.Path, err)
		}
		if config.RuntimeOptions.TFM == framework {
			return nil
		}
	}
	return fmt.Errorf("expected a managed %s Lambda assembly with matching .deps.json and .runtimeconfig.json at the publish root", framework)
}
