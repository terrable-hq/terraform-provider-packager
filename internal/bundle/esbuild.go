package bundle

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// bundleNode uses embedded esbuild and never invokes Node.js, npm or plugins.
func bundleNode(ctx context.Context, r Request) ([]File, error) {
	entrypoint, workingDirectory, outputDirectory := r.Entrypoint, r.WorkingDirectory, r.OutputDirectory
	engines := []api.Engine{{Name: api.EngineNode, Version: runtimeVersion(r.TargetRuntime)}}
	outputFile := filepath.Join(outputDirectory, "index.js")
	build, buildErr := api.Context(api.BuildOptions{
		AbsWorkingDir: workingDirectory,
		EntryPoints:   []string{entrypoint},
		Outfile:       outputFile,
		Bundle:        true,
		Platform:      api.PlatformNode,
		Engines:       engines,
		Format:        api.FormatCommonJS,
		LogLevel:      api.LogLevelSilent,
		// Inspect outputs before writing: the ZIP contract is exactly index.js.
		// In particular, never silently discard a generated CSS or asset file.
		Write: false,
	})
	if buildErr != nil {
		return nil, formatBuildErrors(buildErr.Errors)
	}
	defer build.Dispose()
	cancelled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		build.Cancel()
		close(cancelled)
	})
	defer func() {
		// Don't dispose the build while a cancellation callback still uses it.
		if !stop() {
			<-cancelled
		}
	}()

	result := build.Rebuild()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(result.Errors) > 0 {
		return nil, formatBuildErrors(result.Errors)
	}
	if len(result.OutputFiles) != 1 || filepath.Clean(result.OutputFiles[0].Path) != filepath.Clean(outputFile) {
		return nil, errors.New("esbuild must produce a single JavaScript bundle; CSS and additional assets are not supported")
	}
	return []File{{Path: "index.js", Mode: 0644, Data: result.OutputFiles[0].Contents}}, nil
}

func formatBuildErrors(messages []api.Message) error {
	formatted := api.FormatMessages(messages, api.FormatMessagesOptions{Kind: api.ErrorMessage, Color: false})
	return fmt.Errorf("esbuild: %s", strings.TrimSpace(strings.Join(formatted, "\n")))
}
