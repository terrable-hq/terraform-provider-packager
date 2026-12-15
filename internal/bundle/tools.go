package bundle

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// runTool keeps machine-readable stdout separate from build diagnostics.
func runTool(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), env...)
	// Child processes can keep output pipes open after cancellation.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%s: %w\n%s", name, err, strings.TrimSpace(string(out)+"\n"+string(exit.Stderr)))
		}
		return nil, fmt.Errorf("run %s: %w", name, err)
	}
	return out, nil
}
