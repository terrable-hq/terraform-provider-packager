package bundle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustBuildRequiresCargo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	writeSource(t, root, "api/src/bin/mailbox-messages.rs", "fn main() {}")
	writeSource(t, root, ".terrable/build/hello.zip", "previous artifact")
	_, err := Build(t.Context(), Request{TargetRuntime: "provided.al2023",
		Name: "hello", Entrypoint: "./api/src/bin/mailbox-messages.rs", WorkingDirectory: root,
	})
	if err == nil || !strings.Contains(err.Error(), "cargo") {
		t.Fatalf("expected a missing cargo diagnostic, got %v", err)
	}
	contents, err := os.ReadFile(filepath.Join(root, ".terrable/build/hello.zip"))
	if err != nil || string(contents) != "previous artifact" {
		t.Fatalf("failed build replaced previous artifact: %q, %v", contents, err)
	}
}

func TestRustBuildHonoursCancellation(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "src/main.rs", "fn main() {}")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Build(ctx, Request{TargetRuntime: "provided.al2023",
		Name: "cancelled", Entrypoint: "src/main.rs", WorkingDirectory: root,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context cancellation", err)
	}
}
