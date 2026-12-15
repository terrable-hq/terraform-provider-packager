package bundle

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func dotnetFramework(target string) string {
	return "net" + runtimeVersion(target) + ".0"
}

func defaultDotnetHandler(r Request, files []File) (string, error) {
	assemblies, err := publishedDotnetAssemblies(files, dotnetFramework(r.TargetRuntime))
	if err != nil {
		return "", err
	}
	if len(assemblies) != 1 {
		return "", fmt.Errorf("multiple published .NET assemblies for %s, specify the handler explicitly", r.Entrypoint)
	}
	assembly := assemblies[0]
	name := strings.TrimSuffix(assembly.Path, ".dll")
	if filepath.Ext(r.Entrypoint) == ".cs" {
		return name, nil
	}
	// A managed executable also has a .dll suffix. Use the published PE
	// header so inherited or conditional MSBuild settings are respected.
	image, err := pe.NewFile(bytes.NewReader(assembly.Data))
	if err != nil {
		return "", fmt.Errorf("read .NET assembly %s: %w", assembly.Path, err)
	}
	defer image.Close()
	if image.Characteristics&pe.IMAGE_FILE_DLL == 0 {
		return name, nil
	}
	return name + "::" + name + ".Function::FunctionHandler", nil
}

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
	framework := dotnetFramework(req.TargetRuntime)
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
	if _, err := publishedDotnetAssemblies(files, framework); err != nil {
		return nil, err
	}
	return files, nil
}

// Projects may override AssemblyName. Verify the published set without
// assuming that either the Terraform name or project basename is the assembly.
func publishedDotnetAssemblies(files []File, framework string) ([]File, error) {
	byPath := make(map[string]File, len(files))
	for _, file := range files {
		byPath[file.Path] = file
	}
	var assemblies []File
	for _, file := range files {
		stem, ok := strings.CutSuffix(file.Path, ".runtimeconfig.json")
		if !ok || stem == "" || strings.Contains(stem, "/") {
			continue
		}
		assembly, hasAssembly := byPath[stem+".dll"]
		_, hasDeps := byPath[stem+".deps.json"]
		if !hasAssembly || !hasDeps {
			continue
		}
		var config struct {
			RuntimeOptions struct{ TFM string }
		}
		if err := json.Unmarshal(file.Data, &config); err != nil {
			return nil, fmt.Errorf("read %q: %w", file.Path, err)
		}
		if config.RuntimeOptions.TFM == framework {
			assemblies = append(assemblies, assembly)
		}
	}
	if len(assemblies) == 0 {
		return nil, fmt.Errorf("expected a managed %s Lambda assembly with matching .deps.json and .runtimeconfig.json at the publish root", framework)
	}
	return assemblies, nil
}
