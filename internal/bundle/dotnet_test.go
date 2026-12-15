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
	req := Request{TargetRuntime: "dotnet10", Entrypoint: "Handler.cs"}
	if got, err := defaultDotnetHandler(req, files); err != nil || got != "Api" {
		t.Fatalf("standalone handler = %q, %v, want published assembly Api", got, err)
	}
	if _, err := publishedDotnetAssemblies(files, "net8.0"); err == nil {
		t.Fatal("accepted an incompatible target framework")
	}
	if _, err := publishedDotnetAssemblies(files[:2], "net10.0"); err == nil {
		t.Fatal("accepted a missing dependency manifest")
	}
	multiple := append(files, File{Path: "Tool.dll"}, File{Path: "Tool.deps.json"},
		File{Path: "Tool.runtimeconfig.json", Data: files[1].Data})
	req.Entrypoint = "Orders.csproj"
	if _, err := defaultDotnetHandler(req, multiple); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("expected ambiguous managed assemblies to fail, got %v", err)
	}
	files[2].Path = "Another.deps.json"
	if _, err := publishedDotnetAssemblies(files, "net10.0"); err == nil {
		t.Fatal("accepted an unrelated dependency manifest")
	}
}

func TestDotnetIntegrationDefaultHandler(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to publish .NET functions")
	}
	for _, tc := range []struct{ outputType, want string }{
		{"Library", "Custom.Api::Custom.Api.Function::FunctionHandler"},
		{"Exe", "Custom.Api"},
	} {
		t.Run(tc.outputType, func(t *testing.T) {
			root := t.TempDir()
			writeSource(t, root, "Orders.csproj", `
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net10.0</TargetFramework>
    <AssemblyName>Custom.Api</AssemblyName>
    <OutputType>`+tc.outputType+`</OutputType>
  </PropertyGroup>
</Project>`)
			writeSource(t, root, "Function.cs", `
namespace Custom.Api;
public class Function {
    public string FunctionHandler(string input) => "Hello " + input;
    public static void Main() { }
}`)
			req := Request{Name: "Inbox", TargetRuntime: "dotnet10", WorkingDirectory: root, Entrypoint: "Orders.csproj"}
			result, err := Build(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if result.ResolvedHandler != tc.want {
				t.Fatalf("handler = %q, want %q", result.ResolvedHandler, tc.want)
			}
			if tc.outputType == "Library" {
				dir := unpackDotnet(t, result.ArtifactPath)
				writeSource(t, dir, "Invoke.cs", `
#:property PublishAot=false
using System.Reflection;
var parts = args[0].Split("::");
var type = Assembly.LoadFrom(parts[0] + ".dll").GetType(parts[1], true)!;
var result = type.GetMethod(parts[2])!.Invoke(Activator.CreateInstance(type), ["world"]);
if (!Equals(result, "Hello world")) throw new Exception("Unexpected result");
`)
				if _, err := runTool(t.Context(), dir, nil, "dotnet", "run", "--file", "Invoke.cs", "--", result.ResolvedHandler); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDotnetIntegration(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to publish .NET functions")
	}
	for _, tc := range []struct{ name, entry, edit, handler string }{
		{"dotnet-file", "Messages.cs", "Messages.cs", "Messages"},
		{"dotnet-project", "Orders/Orders.csproj >> Orders::Api.Messages::List", "Shared/Greeting.cs", "Orders::Api.Messages::List"},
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
			build := func(want string) Result {
				t.Helper()
				result, err := Build(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				if result.ResolvedHandler != want {
					t.Fatalf("handler = %q, want %q", result.ResolvedHandler, want)
				}
				return result
			}
			first := build(tc.handler)
			nextHandler := tc.handler
			if !standalone {
				assertDotnetResponses(t, first.ArtifactPath, ".NET")
				nextHandler = "Orders::Api.Messages::Create"
				req.Entrypoint = "Orders/Orders.csproj >> " + nextHandler
			}
			next := build(nextHandler)
			if next.Base64SHA256 != first.Base64SHA256 || next.ArtifactPath != first.ArtifactPath {
				t.Fatal("unchanged .NET publish produced a different ZIP")
			}
			source, err := os.ReadFile(filepath.Join(root, tc.edit))
			if err != nil {
				t.Fatal(err)
			}
			writeSource(t, root, tc.edit, strings.ReplaceAll(string(source), "from .NET", "from updated"))
			changed := build(nextHandler)
			if changed.Base64SHA256 == first.Base64SHA256 {
				t.Fatalf("editing %s did not change the ZIP", tc.edit)
			}
			if !standalone {
				assertDotnetResponses(t, changed.ArtifactPath, "updated")
			}
		})
	}
}

func unpackDotnet(t *testing.T, artifact string) string {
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
	return dir
}

// Load the packaged project and its referenced assembly directly. Both Lambda
// handler strings must work against the exact same published files.
func assertDotnetResponses(t *testing.T, artifact, want string) {
	t.Helper()
	dir := unpackDotnet(t, artifact)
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
