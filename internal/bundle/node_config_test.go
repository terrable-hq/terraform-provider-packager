package bundle

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeVersion(t *testing.T) {
	for _, tc := range []struct{ spec, want string }{
		{"24.x", "24.0.0"},
		{">=22", "22.0.0"},
		{"^20.10.0", "20.10.0"},
		{"~18.19.1", "18.19.1"},
		{">=22.12.0 || ^20.19.0", "20.19.0"},
		{"18.16 - 20", "18.16.0"},
		{">20.0.0 <21", "20.0.1"},
		{">22", "23.0.0"},
		{"*", ""},
		{"<24", ""},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			manifest := fmt.Sprintf(`{"engines":{"node":%q}}`, tc.spec)
			if got, err := nodeVersion([]byte(manifest)); err != nil || got != tc.want {
				t.Fatalf("nodeVersion = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestNodeVersionInvalidManifest(t *testing.T) {
	for _, manifest := range []string{
		`{"engines":`,
		`{"engines":{"node":null}}`,
		`{"engines":{"node":22}}`,
		`{"engines":{"node":">=22 <20"}}`,
	} {
		if _, err := nodeVersion([]byte(manifest)); err == nil {
			t.Errorf("expected error for %s", manifest)
		}
	}
}

func TestNodeBuildUsesNearestPackage(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	writeSource(t, root, "package.json", `{"engines":{"node":"14.x"}}`)
	writeSource(t, root, "api/tsconfig.json", `{"compilerOptions":{"target":"ES2019","paths":{"@message":["./src/message.ts"]}}}`)
	writeSource(t, root, "api/src/message.ts", `export const message: string = "from alias";`)

	for _, ext := range []string{"ts", "js"} {
		t.Run(ext, func(t *testing.T) {
			entry := "api/src/handler." + ext
			writeSource(t, root, entry, `
import { message } from "@message";
export function handler(event) { event.name ??= message; return event.name; }
`)
			req := Request{Name: "handler", Entrypoint: entry, WorkingDirectory: root}
			for _, test := range []struct {
				manifest       string
				keepAssignment bool
			}{
				{`{"engines":{"node":"14.x"}}`, false},
				{`{"engines":{"node":">=22"}}`, true},
				{`{"private":true}`, true}, // Do not inherit the workspace's Node 14 target.
			} {
				writeSource(t, root, "api/package.json", test.manifest)
				result, err := Build(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				js := readBundle(t, result.ArtifactPath)
				if !strings.Contains(js, "from alias") {
					t.Error("tsconfig path alias was not bundled")
				}
				if strings.Contains(js, "??=") != test.keepAssignment {
					t.Errorf("with %s, want ??= preserved: %t", test.manifest, test.keepAssignment)
				}
			}
		})
	}
}

func TestNodeBuildInvalidEnginePreservesArtifact(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "src/handler.js", `exports.handler = () => "ok";`)
	writeSource(t, root, ".terrable/build/handler.zip", "previous artifact")
	writeSource(t, root, "package.json", `{"engines":{"node":"invalid"}}`)
	_, err := Build(t.Context(), Request{Name: "handler", Entrypoint: "src/handler.js", WorkingDirectory: root})
	if err == nil || !strings.Contains(err.Error(), "package.json") || !strings.Contains(err.Error(), "engines.node") {
		t.Fatalf("expected a diagnostic identifying package.json and engines.node, got %v", err)
	}
	after, err := os.ReadFile(filepath.Join(root, ".terrable/build/handler.zip"))
	if err != nil || string(after) != "previous artifact" {
		t.Fatalf("invalid engine changed the last good ZIP: %v", err)
	}
}
