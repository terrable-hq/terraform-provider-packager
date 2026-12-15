package bundle

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDotnetPublishedAssembly(t *testing.T) {
	files := []File{
		{Path: "Api.dll"},
		{Path: "Api.runtimeconfig.json", Data: []byte(`{"runtimeOptions":{"tfm":"net10.0"}}`)},
		{Path: "Api.deps.json"},
	}
	if err := checkDotnetPublish(files, "net10.0"); err != nil {
		t.Fatal(err)
	}
	if err := checkDotnetPublish(files, "net8.0"); err == nil {
		t.Fatal("accepted an incompatible target framework")
	}
	if err := checkDotnetPublish(files[:2], "net10.0"); err == nil {
		t.Fatal("accepted a missing dependency manifest")
	}
	files[2].Path = "Another.deps.json"
	if err := checkDotnetPublish(files, "net10.0"); err == nil {
		t.Fatal("accepted an unrelated dependency manifest")
	}
}

func TestDotnetIntegration(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to publish .NET functions")
	}
	for _, tc := range []struct{ name, entry, edit string }{
		{"dotnet-file", "Messages.cs", "Messages.cs"},
		{"dotnet-project", "Orders/Orders.csproj", "Shared/Greeting.cs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "tests", "lambda", tc.name))); err != nil {
				t.Fatal(err)
			}
			standalone := tc.name == "dotnet-file"
			if standalone {
				writeSource(t, root, "Adjacent.csproj", "invalid XML")
				writeSource(t, root, "Directory.Build.props", "invalid XML")
				writeSource(t, root, "Unrelated.cs", "this must never compile")
			}
			req := Request{Name: "MailboxMessages", TargetRuntime: "dotnet10", WorkingDirectory: root, Entrypoint: tc.entry}
			build := func() Result {
				t.Helper()
				result, err := Build(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			first := build()
			if next := build(); next.Base64SHA256 != first.Base64SHA256 {
				t.Fatal("unchanged .NET publish produced a different ZIP")
			}
			if !standalone {
				assertDotnetResponses(t, first.ArtifactPath, ".NET")
			}
			source, err := os.ReadFile(filepath.Join(root, tc.edit))
			if err != nil {
				t.Fatal(err)
			}
			writeSource(t, root, tc.edit, strings.ReplaceAll(string(source), "from .NET", "from updated"))
			changed := build()
			if changed.Base64SHA256 == first.Base64SHA256 {
				t.Fatalf("editing %s did not change the ZIP", tc.edit)
			}
			if !standalone {
				assertDotnetResponses(t, changed.ArtifactPath, "updated")
			}
		})
	}
}

// Load the packaged project and its referenced assembly directly. Both Lambda
// handler strings must work against the exact same published files.
func assertDotnetResponses(t *testing.T, artifact, want string) {
	t.Helper()
	z, err := zip.OpenReader(artifact)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	dir := t.TempDir()
	if err := os.CopyFS(dir, &z.Reader); err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "Invoke.cs", `
#:property PublishAot=false
using System.Reflection;
using System.Text.Json;
using System.Runtime.Loader;

var load = AssemblyLoadContext.Default;
load.Resolving += (_, name) => load.LoadFromAssemblyPath(Path.GetFullPath(name.Name + ".dll"));
var type = load.LoadFromAssemblyPath(Path.GetFullPath("Orders.dll")).GetType("Api.Messages")!;
var handler = Activator.CreateInstance(type);
var request = JsonSerializer.SerializeToElement(new { routeKey = "GET /orders" });
foreach (var (name, status) in new[] { ("List", 200), ("Create", 201) }) {
    var result = JsonSerializer.SerializeToElement(type.GetMethod(name)!.Invoke(handler, [request]));
    if (result.GetProperty("statusCode").GetInt32() != status ||
        result.GetProperty("body").GetString() != "GET /orders from " + args[0])
        throw new Exception(result.ToString());
}
`)
	if _, err := runTool(t.Context(), dir, nil, "dotnet", "run", "--file", "Invoke.cs", "--", want); err != nil {
		t.Fatal(err)
	}
}
