package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/scanner"
)

// The selected module is the only deployment unit. Maven and Gradle decide
// which sibling projects must be built and what belongs on its runtime classpath.
type javaProject struct {
	root, module, tool string
}

// Lambda's RequestHandler and RequestStreamHandler conventions use the public
// class name alone. Java packages need not match the source directory layout.
func defaultJavaHandler(r Request, files []File) (string, error) {
	source, err := os.Open(r.Entrypoint)
	if err != nil {
		return "", err
	}
	defer source.Close()
	var tokens scanner.Scanner
	tokens.Init(source)
	tokens.Mode = scanner.ScanIdents | scanner.ScanComments | scanner.SkipComments
	var name strings.Builder
	if tokens.Scan() == scanner.Ident && tokens.TokenText() == "package" {
		for token := tokens.Scan(); token != ';'; token = tokens.Scan() {
			if token == scanner.EOF {
				return "", fmt.Errorf("unterminated package declaration in %s", r.Entrypoint)
			}
			name.WriteString(tokens.TokenText())
		}
		name.WriteByte('.')
	}
	name.WriteString(strings.TrimSuffix(filepath.Base(r.Entrypoint), ".java"))
	handler := name.String()
	class := strings.ReplaceAll(handler, ".", "/") + ".class"
	for _, f := range files {
		jar, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
		if err != nil {
			return "", fmt.Errorf("read %q: %w", f.Path, err)
		}
		for _, entry := range jar.File {
			if entry.Name == class {
				return handler, nil
			}
		}
	}
	return "", fmt.Errorf("Java handler class %q for %s is missing from the runtime JARs", handler, r.Entrypoint)
}

func buildJava(ctx context.Context, req Request) ([]File, error) {
	project, err := findJavaProject(req.Entrypoint, req.WorkingDirectory)
	if err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp("", "packager-java-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	root := filepath.Join(temp, "source")
	if err := copyProject(project.root, root, req.OutputDirectory, "target", "build", ".gradle"); err != nil {
		return nil, err
	}
	version := runtimeVersion(req.TargetRuntime)
	var files []File
	switch project.tool {
	case "mvn":
		files, err = buildMaven(ctx, root, project.module, version)
	case "gradle":
		files, err = buildGradle(ctx, root, project.module, version)
	}
	if err != nil {
		return nil, err
	}
	java, err := strconv.Atoi(version)
	if err != nil {
		return nil, err
	}
	if err := checkJavaLibraries(files, java); err != nil {
		return nil, err
	}
	return files, nil
}

func findJavaProject(entry, boundary string) (javaProject, error) {
	rel, err := filepath.Rel(boundary, entry)
	if err != nil || !filepath.IsLocal(rel) {
		return javaProject{}, fmt.Errorf("Java source %q must be under working_directory", entry)
	}
	prefix, _, ok := strings.Cut("/"+filepath.ToSlash(rel), "/src/main/java/")
	if !ok {
		return javaProject{}, fmt.Errorf("Java source %q must be in src/main/java", entry)
	}
	module := filepath.Join(boundary, filepath.FromSlash(strings.TrimPrefix(prefix, "/")))
	tool, err := javaBuildTool(module)
	if err != nil {
		return javaProject{}, err
	}

	var root string
	switch tool {
	case "mvn":
		root, err = mavenRoot(module, boundary)
	case "gradle":
		root, err = gradleRoot(module, boundary)
	}
	if err != nil {
		return javaProject{}, err
	}
	relative, err := filepath.Rel(root, module)
	return javaProject{root: root, module: relative, tool: tool}, err
}

func javaBuildTool(module string) (string, error) {
	var tool string
	for _, file := range []string{"pom.xml", "build.gradle", "build.gradle.kts"} {
		_, err := os.Stat(filepath.Join(module, file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if tool != "" {
			return "", fmt.Errorf("ambiguous Java build files in %q", module)
		}
		tool = "gradle"
		if file == "pom.xml" {
			tool = "mvn"
		}
	}
	if tool == "" {
		return "", fmt.Errorf("expected pom.xml, build.gradle or build.gradle.kts in %q", module)
	}
	return tool, nil
}

func gradleRoot(module, boundary string) (string, error) {
	for dir := module; ; dir = filepath.Dir(dir) {
		for _, name := range []string{"settings.gradle", "settings.gradle.kts"} {
			_, err := os.Stat(filepath.Join(dir, name))
			if err == nil {
				return dir, nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
		if dir == boundary || filepath.Dir(dir) == dir {
			return module, nil
		}
	}
}

// A parent POM need not aggregate the child. Only join a reactor that
// explicitly lists the module (or a nested aggregator).
func mavenRoot(module, boundary string) (string, error) {
	root := module
	for dir := module; dir != boundary && filepath.Dir(dir) != dir; {
		dir = filepath.Dir(dir)
		data, err := os.ReadFile(filepath.Join(dir, "pom.xml"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		var pom struct {
			Modules []string `xml:"modules>module"`
		}
		if err := xml.Unmarshal(data, &pom); err != nil {
			return "", fmt.Errorf("read %s/pom.xml: %w", dir, err)
		}
		for _, child := range pom.Modules {
			if filepath.Join(dir, strings.TrimSpace(child)) == root {
				root = dir
				break
			}
		}
	}
	return root, nil
}

// Windows may give the runner a short (8.3) temporary path that Maven
// expands in the reactor. Select the module by its POM coordinates so the
// match is independent of spelling and of the module directory name.
func mavenSelector(root, module string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, module, "pom.xml"))
	if err != nil {
		return "", err
	}
	var pom struct {
		Group       string `xml:"groupId"`
		ParentGroup string `xml:"parent>groupId"`
		Artifact    string `xml:"artifactId"`
	}
	if err := xml.Unmarshal(data, &pom); err != nil {
		return "", err
	}
	group := strings.TrimSpace(pom.Group)
	if group == "" {
		group = strings.TrimSpace(pom.ParentGroup)
	}
	artifact := strings.TrimSpace(pom.Artifact)
	if artifact == "" || strings.Contains(group+artifact, "${") {
		// Maven must evaluate expressions in the effective model itself.
		return filepath.ToSlash(module), nil
	}
	return group + ":" + artifact, nil
}

func buildMaven(ctx context.Context, root, module, version string) ([]File, error) {
	args := []string{"--batch-mode", "--no-transfer-progress", "-Dmaven.test.skip=true", "-Dmaven.compiler.release=" + version,
		"-Dproject.build.outputTimestamp=2000-01-01T00:00:00Z", "-DincludeScope=runtime",
		"-Dmdep.prependGroupId=true"}
	if module != "." {
		selector, err := mavenSelector(root, module)
		if err != nil {
			return nil, fmt.Errorf("read Maven module %s: %w", module, err)
		}
		args = append(args, "--projects", selector, "--also-make")
	}
	args = append(args, "package", "org.apache.maven.plugins:maven-dependency-plugin:3.8.1:copy-dependencies")
	if _, err := runTool(ctx, root, nil, "mvn", args...); err != nil {
		return nil, err
	}
	target := filepath.Join(root, module, "target")
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	var files []File
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".jar") || strings.HasSuffix(e.Name(), "-sources.jar") || strings.HasSuffix(e.Name(), "-javadoc.jar") {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink Maven artifact %q", e.Name())
		}
		data, err := os.ReadFile(filepath.Join(target, e.Name()))
		if err != nil {
			return nil, err
		}
		files = append(files, File{Path: "lib/" + e.Name(), Data: data, Mode: 0o644})
	}
	if len(files) != 1 {
		return nil, fmt.Errorf("expected one application JAR in %q, found %d", target, len(files))
	}
	deps := filepath.Join(target, "dependency")
	if _, err := os.Stat(deps); errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	libraries, err := filesFromDirectory(deps, "lib")
	if err != nil {
		return nil, err
	}
	return append(files, libraries...), nil
}

// A temporary init script works with both Kotlin and Groovy builds. The task
// inputs carry Gradle's own dependency graph, including project JAR producers.
const javaGradleInit = `
allprojects { p ->
    p.pluginManager.withPlugin('java') {
        p.tasks.withType(AbstractArchiveTask).configureEach {
            preserveFileTimestamps = false
            reproducibleFileOrder = true
        }
        p.tasks.withType(JavaCompile).configureEach {
            options.release.convention(Integer.parseInt(System.getProperty("packager.java")))
        }
        if (p.projectDir.canonicalFile == new File(System.getProperty("packager.module")).canonicalFile) {
            p.tasks.register("packagerLambda", Sync) {
                from(p.tasks.named("jar"))
                from(p.configurations.runtimeClasspath)
                into(System.getProperty("packager.output"))
                duplicatesStrategy = DuplicatesStrategy.FAIL
            }
        }
    }
}
`

func buildGradle(ctx context.Context, root, module, version string) ([]File, error) {
	initFile := filepath.Join(filepath.Dir(root), "lambda.gradle")
	output := filepath.Join(filepath.Dir(root), "jars")
	if err := os.WriteFile(initFile, []byte(javaGradleInit), 0o600); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, module)
	if _, err := runTool(ctx, dir, nil, "gradle", "--init-script", initFile, "--console=plain", "-Dpackager.module="+dir,
		"-Dpackager.output="+output, "-Dpackager.java="+version, "packagerLambda"); err != nil {
		return nil, err
	}
	return filesFromDirectory(output, "lib")
}

func checkJavaLibraries(files []File, java int) error {
	if len(files) == 0 {
		return errors.New("Java build produced no runtime JARs")
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Path, ".jar") {
			return fmt.Errorf("unsupported Java runtime dependency %q, expected JAR", f.Path)
		}
		jar, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
		if err != nil {
			return fmt.Errorf("read %q: %w", f.Path, err)
		}
		for _, entry := range jar.File {
			if !strings.HasSuffix(entry.Name, ".class") || strings.HasPrefix(entry.Name, "META-INF/versions/") {
				continue
			}
			source, err := entry.Open()
			if err != nil {
				return err
			}
			var header [8]byte
			_, err = io.ReadFull(source, header[:])
			source.Close()
			if err != nil || binary.BigEndian.Uint32(header[:4]) != 0xcafebabe {
				return fmt.Errorf("invalid Java class %s in %s", entry.Name, f.Path)
			}
			// The class file major version for Java N is N + 44.
			if required := int(binary.BigEndian.Uint16(header[6:])) - 44; required > java {
				return fmt.Errorf("%s in %s requires Java %d, target is Java %d", entry.Name, f.Path, required, java)
			}
		}
	}
	return nil
}
