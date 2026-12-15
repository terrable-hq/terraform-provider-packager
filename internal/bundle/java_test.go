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

func TestJavaClassCompatibility(t *testing.T) {
	var jar bytes.Buffer
	w := zip.NewWriter(&jar)
	for _, entry := range []struct {
		name  string
		major byte
	}{
		{"example/Messages.class", 65}, // Java 21
		{"META-INF/versions/25/example/Messages.class", 69},
	} {
		file, err := w.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, entry.major}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	files := []File{{Path: "lib/orders.jar", Data: jar.Bytes()}}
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
	for _, tool := range []string{"maven", "gradle"} {
		t.Run(tool, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "tests", "lambda", tool))); err != nil {
				t.Fatal(err)
			}
			writeSource(t, root, "admin/src/main/java/example/Broken.java", "this module must not compile")
			req := Request{Name: "Messages", TargetRuntime: "java21", WorkingDirectory: root, Entrypoint: "orders/src/main/java/example/Messages.java"}
			build := func() Result {
				t.Helper()
				r, err := Build(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			first := build()
			assertJavaResponse(t, first.ArtifactPath, "Java")
			if next := build(); next.Base64SHA256 != first.Base64SHA256 {
				t.Fatal("unchanged Java project produced a different ZIP")
			}
			writeSource(t, root, "shared/src/main/resources/language.txt", "updated")
			changed := build()
			if changed.Base64SHA256 == first.Base64SHA256 {
				t.Fatal("shared module edit did not change the ZIP")
			}
			assertJavaResponse(t, changed.ArtifactPath, "updated")
		})
	}
}

func assertJavaResponse(t *testing.T, artifact, want string) {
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
	writeSource(t, dir, "Invoke.java", `
import java.util.Map;
class Invoke {
    public static void main(String[] args) {
        var response = new example.Messages().list(Map.of("routeKey", "GET /orders"));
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
