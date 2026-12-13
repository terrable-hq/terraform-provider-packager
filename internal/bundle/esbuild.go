package bundle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// buildNode uses embedded esbuild and never invokes Node.js, npm or plugins.
func buildNode(ctx context.Context, entrypoint, workingDirectory, outputDirectory string) (payload, error) {
	engines, err := nodeEngines(entrypoint)
	if err != nil {
		return payload{}, err
	}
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
		return payload{}, formatBuildErrors(buildErr.Errors)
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
		return payload{}, err
	}
	if len(result.Errors) > 0 {
		return payload{}, formatBuildErrors(result.Errors)
	}
	if len(result.OutputFiles) != 1 || filepath.Clean(result.OutputFiles[0].Path) != filepath.Clean(outputFile) {
		return payload{}, errors.New("esbuild must produce a single JavaScript bundle; CSS and additional assets are not supported")
	}
	return payload{
		content: io.NopCloser(bytes.NewReader(result.OutputFiles[0].Contents)),
		name:    "index.js",
		mode:    0o644,
	}, nil
}

func formatBuildErrors(messages []api.Message) error {
	formatted := api.FormatMessages(messages, api.FormatMessagesOptions{Kind: api.ErrorMessage, Color: false})
	return fmt.Errorf("esbuild: %s", strings.TrimSpace(strings.Join(formatted, "\n")))
}
