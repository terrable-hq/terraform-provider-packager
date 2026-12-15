package bundle

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJavaDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, entry                   string
		builds                        map[string]string
		root, module, tool, wantError string
	}{
		{"nested Maven reactor", "api/orders/src/main/java/pkg/Messages.java", map[string]string{
			"pom.xml":            "<project><modules><module>api</module></modules></project>",
			"api/pom.xml":        "<project><modules><module>orders</module></modules></project>",
			"api/orders/pom.xml": "<project/>",
		}, ".", "api/orders", "mvn", ""},
		{"unrelated parent", "orders/src/main/java/Messages.java", map[string]string{
			"pom.xml":        "<project><modules><module>other</module></modules></project>",
			"orders/pom.xml": "<project/>",
		}, "orders", ".", "mvn", ""},
		{"Gradle Kotlin", "orders/src/main/java/Messages.java", map[string]string{
			"settings.gradle.kts": "include(\"orders\")", "orders/build.gradle.kts": "",
		}, ".", "orders", "gradle", ""},
		{"ambiguous", "src/main/java/Messages.java", map[string]string{"pom.xml": "", "build.gradle": ""}, "", "", "", "ambiguous"},
		{"test source", "src/test/java/Messages.java", map[string]string{"pom.xml": ""}, "", "", "", "src/main/java"},
		{"no module", "src/main/java/Messages.java", nil, "", "", "", "pom.xml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for path, contents := range tc.builds {
				writeSource(t, root, path, contents)
			}
			got, err := findJavaProject(filepath.Join(root, tc.entry), root)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected %q, got %v", tc.wantError, err)
				}
				return
			}
			want := javaProject{filepath.Join(root, tc.root), filepath.FromSlash(tc.module), tc.tool}
			if err != nil || got != want {
				t.Fatalf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func javaTestJar(t *testing.T, classes map[string]byte) []File {
	t.Helper()
	var jar bytes.Buffer
	w := zip.NewWriter(&jar)
	for name, major := range classes {
		file, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, major}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return []File{{Path: "lib/orders.jar", Data: jar.Bytes()}}
}

func TestJavaDefaultHandler(t *testing.T) {
	files := javaTestJar(t, map[string]byte{
		"example/messages/api/Messages.class": 65,
		"unrelated/Messages.class":            65,
		"Messages.class":                      65,
	})
	for _, tc := range []struct{ name, source, want string }{
		{"declared package", "/* package unrelated; */\n// package fake;\npackage example /* note */ . messages.\napi;\npublic class Messages {}", "example.messages.api.Messages"},
		{"unnamed package", "// package unrelated;\npublic class Messages {}", "Messages"},
		{"missing compiled class", "package other; public class Messages {}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			const source = "src/main/java/unrelated/Messages.java"
			writeSource(t, root, source, tc.source)
			got, err := defaultJavaHandler(Request{Entrypoint: filepath.Join(root, source)}, files)
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "other.Messages") {
					t.Fatalf("expected missing class diagnostic, got %v", err)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("handler = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestJavaClassCompatibility(t *testing.T) {
	files := javaTestJar(t, map[string]byte{
		"example/Messages.class":                      65, // Java 21
		"META-INF/versions/25/example/Messages.class": 69,
	})
	if err := checkJavaLibraries(files, 21); err != nil {
		t.Fatal(err)
	}
	if err := checkJavaLibraries(files, 17); err == nil || !strings.Contains(err.Error(), "requires Java 21") {
		t.Fatalf("expected Java target mismatch, got %v", err)
	}
}

func TestJavaIntegration(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to build Java projects")
	}
	const source = "orders/src/main/java/example/Messages.java"
	for _, tc := range []struct{ tool, entrypoint, handler string }{
		{"maven", source + " >> example.Messages::list", "example.Messages::list"},
		{"gradle", source, "example.Messages"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "tests", "lambda", tc.tool))); err != nil {
				t.Fatal(err)
			}
			writeSource(t, root, "admin/src/main/java/example/Broken.java", "this module must not compile")
			req := Request{Name: "Messages", TargetRuntime: "java21", WorkingDirectory: root, Entrypoint: tc.entrypoint}
			build := func() Result {
				t.Helper()
				r, err := Build(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				if r.ResolvedHandler != tc.handler {
					t.Fatalf("handler = %q, want %q", r.ResolvedHandler, tc.handler)
				}
				return r
			}
			first := build()
			assertJavaResponse(t, first, "Java")
			if next := build(); next.Base64SHA256 != first.Base64SHA256 {
				t.Fatal("unchanged Java project produced a different ZIP")
			}
			writeSource(t, root, "shared/src/main/resources/language.txt", "updated")
			changed := build()
			if changed.Base64SHA256 == first.Base64SHA256 {
				t.Fatal("shared module edit did not change the ZIP")
			}
			assertJavaResponse(t, changed, "updated")
		})
	}
}

func assertJavaResponse(t *testing.T, result Result, want string) {
	t.Helper()
	z, err := zip.OpenReader(result.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	dir := t.TempDir()
	if err := os.CopyFS(dir, &z.Reader); err != nil {
		t.Fatal(err)
	}
	class, method, explicit := strings.Cut(result.ResolvedHandler, "::")
	call := "handleRequest(event, null)"
	if explicit {
		call = method + "(event)"
	}
	writeSource(t, dir, "Invoke.java", `
import java.util.Map;
class Invoke {
    public static void main(String[] args) {
        var event = Map.<String, Object>of("routeKey", "GET /orders");
        var response = new `+class+`().`+call+`;
        System.out.print(response.get("body"));
    }
}`)
	output, err := runTool(t.Context(), dir, nil, "java", "--class-path", filepath.Join("lib", "*"), "Invoke.java")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(output)); got != "GET /orders from "+want {
		t.Fatalf("unexpected handler response %q", got)
	}
}

func TestMavenSelectorUsesModuleIdentity(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ group, want string }{
		{"", "parent.group:orders-api"},
		{"<groupId>custom.group</groupId>", "custom.group:orders-api"},
	} {
		writeSource(t, root, "services/orders/pom.xml", "<project><parent><groupId>parent.group</groupId><artifactId>parent</artifactId></parent>"+tc.group+"<artifactId>orders-api</artifactId></project>")
		got, err := mavenSelector(root, filepath.Join("services", "orders"))
		if err != nil || got != tc.want {
			t.Fatalf("selector = %q, %v, want %q", got, err, tc.want)
		}
	}
}
