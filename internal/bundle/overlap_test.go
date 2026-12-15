package bundle

import (
	"bytes"
	"os"
	"testing"
)

func TestOverlappingPlansKeepOriginalZip(t *testing.T) {
	root := t.TempDir()
	req := Request{TargetRuntime: "nodejs24.x", Name: "handler", Entrypoint: "index.js", WorkingDirectory: root}
	writeSource(t, root, "index.js", "exports.handler = () => require('./helper')")
	writeSource(t, root, "helper.js", "module.exports = 'A'")
	first, err := Build(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := os.ReadFile(first.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, root, "helper.js", "module.exports = 'B'")
	second, err := Build(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(first.ArtifactPath)
	if err != nil || !bytes.Equal(plan, got) || first.ArtifactPath == second.ArtifactPath {
		t.Fatal("planning B overwrote plan A")
	}
}
