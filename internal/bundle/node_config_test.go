package bundle

import (
	"strings"
	"testing"
)

func TestNodeBuildUsesExplicitRuntime(t *testing.T) {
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
			req := Request{TargetRuntime: "nodejs24.x", Name: "handler", Entrypoint: entry, WorkingDirectory: root}
			for _, test := range []struct {
				manifest       string
				keepAssignment bool
			}{
				{`{"engines":{"node":"14.x"}}`, true},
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
