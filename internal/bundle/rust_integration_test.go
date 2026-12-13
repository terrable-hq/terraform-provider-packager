package bundle

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustIntegrationWorkspace(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to build a Rust workspace")
	}
	t.Setenv("CARGO_NET_OFFLINE", "true")
	root := t.TempDir()
	writeSource(t, root, "Cargo.toml", `
[workspace]
members = ["other"]
default-members = ["other"]

[package]
name = "api"
version = "0.1.0"
edition = "2021"

[[bin]]
name = "inbox"
path = "handlers/messages.rs"
`)
	writeSource(t, root, "handlers/messages.rs", `fn main() { println!("{}", api::MESSAGE); }`)
	writeSource(t, root, "src/lib.rs", `pub const MESSAGE: &str = "first";`)
	// A build using the workspace's default members would select the wrong bin.
	writeSource(t, root, "other/Cargo.toml", `
[package]
name = "other"
version = "0.1.0"
edition = "2021"
`)
	writeSource(t, root, "other/src/bin/inbox.rs", `compile_error!("wrong package");`)

	request := Request{
		Name: "MailboxMessages", Entrypoint: "handlers/messages.rs",
		WorkingDirectory: root, OutputDirectory: "custom output",
	}
	first, err := Build(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if first.ArtifactPath != filepath.Join(root, "custom output", "MailboxMessages.zip") {
		t.Fatalf("unexpected artifact path %q", first.ArtifactPath)
	}
	if _, err := os.Stat(filepath.Join(root, "target")); !os.IsNotExist(err) {
		t.Fatalf("expected Cargo build cache under output_directory, got %v", err)
	}

	writeSource(t, root, "src/lib.rs", `pub const MESSAGE: &str = "updated";`)
	second, err := Build(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if second.Base64SHA256 == first.Base64SHA256 {
		t.Error("updating a shared module did not change the ZIP hash")
	}
	before, err := os.ReadFile(second.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}

	writeSource(t, root, "handlers/messages.rs", `compile_error!("broken handler");`)
	if _, err := Build(t.Context(), request); err == nil || !strings.Contains(err.Error(), "broken handler") {
		t.Fatalf("expected Cargo diagnostic, got %v", err)
	}
	after, err := os.ReadFile(second.ArtifactPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("failed compilation changed the last good ZIP: %v", err)
	}

	request.Entrypoint = "src/lib.rs"
	if _, err := Build(t.Context(), request); err == nil || !strings.Contains(err.Error(), "Cargo binary entrypoint") {
		t.Fatalf("expected non-binary entrypoint diagnostic, got %v", err)
	}
}
