package provider

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

type acceptanceFixture struct {
	target    string
	directory string
	handler   string
	check     resource.CheckResourceAttrWithFunc
}

var nodeFixture = acceptanceFixture{
	target: "nodejs24.x", directory: "basic",
	handler: "src/handler.ts",
	check:   checkNodeArtifact,
}

func TestAccBundleDataSourceDefaultOutput(t *testing.T) {
	testAccBundle(t, nodeFixture, "")
}

func TestAccBundleDataSourceCustomOutput(t *testing.T) {
	testAccBundle(t, nodeFixture, "artifacts/lambda")
}

func TestAccBundleHandlerSelection(t *testing.T) {
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("set TF_ACC=1 to run Terraform acceptance tests")
	}
	hideBuildTools(t)
	root := t.TempDir()
	source := `export const handler = () => "default", create = () => "create";`
	if err := os.WriteFile(filepath.Join(root, "messages.ts"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`
data "packager_bundle" "list" {
  name              = "messages"
  target_runtime    = "nodejs24.x"
  handler           = "messages.ts"
  working_directory = %[1]q
}

data "packager_bundle" "create" {
  name              = "messages"
  target_runtime    = "nodejs24.x"
  handler           = "messages.ts >> index.create"
  working_directory = %[1]q
}
`, filepath.ToSlash(root))
	const list = "data.packager_bundle.list"
	const create = "data.packager_bundle.create"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acceptanceProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      acceptanceBundleConfig(root, "messages.ts >>", "", "nodejs24.x"),
				ExpectError: regexp.MustCompile("Invalid Lambda handler"),
			},
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(list, "resolved_handler", "index.handler"),
					resource.TestCheckResourceAttr(create, "handler", "messages.ts >> index.create"),
					resource.TestCheckResourceAttr(create, "resolved_handler", "index.create"),
					resource.TestCheckResourceAttrPair(list, "artifact_path", create, "artifact_path"),
					resource.TestCheckResourceAttrPair(list, "base64sha256", create, "base64sha256"),
				),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestAccBundleDataSourceIgnoresEngineChange(t *testing.T) {
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("set TF_ACC=1 to run Terraform acceptance tests")
	}
	hideBuildTools(t)
	root := t.TempDir()
	source := `exports.handler = event => { event.name ??= "visitor"; return event.name; };`
	if err := os.WriteFile(filepath.Join(root, "handler.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	setEngine := func(version string) func() {
		return func() {
			manifest := fmt.Sprintf(`{"engines":{"node":%q}}`, version)
			if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Only package.json changes between plans. The HCL and source stay fixed.
	config := acceptanceBundleConfig(root, "handler.js", "", "nodejs24.x")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acceptanceProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, PreConfig: setEngine("14.x")},
			{
				Config:    config,
				PreConfig: setEngine(">=22"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestAccBundleDataSourceFirstLock(t *testing.T) {
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("set TF_ACC=1 to run Terraform acceptance tests")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "local"), 0755); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{
		"package.json":       `{"private":true,"dependencies":{"message":"file:./local"}}`,
		"handler.js":         `exports.handler = () => require("message")`,
		"local/package.json": `{"name":"message","version":"1.0.0"}`,
		"local/index.js":     `module.exports = "Hello from Terrable"`,
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	checkBundleAndRepeatPlan(t, root, acceptanceFixture{
		target: "nodejs24.x", handler: "handler.js", check: checkNodeArtifact,
	}, "")
	if data, err := os.ReadFile(filepath.Join(root, "package-lock.json")); err != nil || len(data) == 0 {
		t.Fatalf("expected a generated npm lock: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("unexpected node_modules in checkout: %v", err)
	}
}

func TestAccBundleDataSourceRust(t *testing.T) {
	testAccBundle(t, acceptanceFixture{
		target: "provided.al2023", directory: "rust",
		handler: "./api/src/bin/mailbox-messages.rs",
		check:   checkRustArtifact,
	}, "")
}

func testAccBundle(t *testing.T, fixture acceptanceFixture, outputDirectory string) {
	t.Helper()
	if os.Getenv("TF_ACC") != "1" {
		t.Skip("set TF_ACC=1 to run Terraform acceptance tests")
	}
	if fixture.directory == "basic" {
		hideBuildTools(t)
	}
	workingDirectory := t.TempDir()
	source := filepath.Join("..", "..", "tests", "fixtures", fixture.directory)
	if err := os.CopyFS(workingDirectory, os.DirFS(source)); err != nil {
		t.Fatalf("copy fixture: %v", err)
	}
	checkBundleAndRepeatPlan(t, workingDirectory, fixture, outputDirectory)
}

func checkBundleAndRepeatPlan(t *testing.T, workingDirectory string, fixture acceptanceFixture, outputDirectory string) {
	t.Helper()
	config := acceptanceBundleConfig(workingDirectory, fixture.handler, outputDirectory, fixture.target)
	if outputDirectory == "" {
		outputDirectory = ".terrable/build"
	}
	expectedArtifact := filepath.Join(workingDirectory, outputDirectory)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acceptanceProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  acceptanceBundleChecks(expectedArtifact, fixture.check),
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func hideBuildTools(t *testing.T) {
	t.Helper()
	// Terraform remains a test prerequisite, but no Node.js, npm or bundler
	// executable is visible while the provider packages the fixture.
	terraformPath := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if terraformPath == "" {
		var err error
		terraformPath, err = exec.LookPath("terraform")
		if err != nil {
			t.Fatal("install Terraform or set TF_ACC_TERRAFORM_PATH")
		}
	}
	terraformPath, err := filepath.Abs(terraformPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TF_ACC_TERRAFORM_PATH", terraformPath)
	t.Setenv("PATH", t.TempDir())
}

func acceptanceProviderFactories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"packager": providerserver.NewProtocol6WithError(New("acceptance", nil)()),
	}
}

func acceptanceBundleConfig(workingDirectory, handler, outputDirectory, target string) string {
	outputConfiguration := ""
	if outputDirectory != "" {
		outputConfiguration = fmt.Sprintf("  output_directory  = %q\n", outputDirectory)
	}

	return fmt.Sprintf(`
data "packager_bundle" "handler" {
  name              = "acceptance"
  target_runtime    = %q
  handler           = %q
  working_directory = %q
%s
}

resource "terraform_data" "bundle" {
  input = {
    handler       = data.packager_bundle.handler.resolved_handler
    artifact_path = data.packager_bundle.handler.artifact_path
    base64sha256  = data.packager_bundle.handler.base64sha256
    size          = data.packager_bundle.handler.size
  }
}
`, target, handler, filepath.ToSlash(workingDirectory), outputConfiguration)
}

func acceptanceBundleChecks(dir string, checkArtifact resource.CheckResourceAttrWithFunc) resource.TestCheckFunc {
	const address = "data.packager_bundle.handler"
	var path string
	return resource.ComposeTestCheckFunc(
		resource.TestCheckResourceAttrWith(address, "artifact_path", func(value string) error {
			data, err := os.ReadFile(value)
			if err != nil {
				return err
			}
			expected := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256(data)), "acceptance.zip")
			if value != expected {
				return fmt.Errorf("artifact path %q, want %q", value, expected)
			}
			path = value
			return checkArtifact(path)
		}),
		resource.TestCheckResourceAttrWith(address, "base64sha256", func(v string) error { return checkAcceptanceHash(path)(v) }),
		resource.TestCheckResourceAttrWith(address, "size", func(v string) error { return checkAcceptanceSize(path)(v) }))
}

func readAcceptanceArtifact(path, name string, mode os.FileMode) ([]byte, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open generated artifact: %w", err)
	}
	defer archive.Close()

	if len(archive.File) != 1 || archive.File[0].Name != name {
		return nil, fmt.Errorf("archive entries = %#v, want one %s entry", archive.File, name)
	}
	if got := archive.File[0].Mode(); got != mode {
		return nil, fmt.Errorf("%s mode = %v, want %v", name, got, mode)
	}
	entry, err := archive.File[0].Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer entry.Close()
	return io.ReadAll(entry)
}

func checkNodeArtifact(path string) error {
	contents, err := readAcceptanceArtifact(path, "index.js", 0o644)
	if err != nil {
		return err
	}
	if !bytes.Contains(contents, []byte("Hello from Terrable")) {
		return fmt.Errorf("index.js does not contain the bundled fixture")
	}
	return nil
}

func checkRustArtifact(path string) error {
	contents, err := readAcceptanceArtifact(path, "bootstrap", 0o755)
	if err != nil {
		return err
	}
	binary, err := elf.NewFile(bytes.NewReader(contents))
	if err != nil {
		return fmt.Errorf("read bootstrap ELF: %w", err)
	}
	if binary.Machine != elf.EM_X86_64 || binary.Class != elf.ELFCLASS64 {
		return fmt.Errorf("bootstrap architecture = %s %s, want x86_64", binary.Machine, binary.Class)
	}
	for _, prog := range binary.Progs {
		if prog.Type == elf.PT_INTERP {
			return fmt.Errorf("bootstrap depends on a dynamic loader")
		}
	}
	if !bytes.Contains(contents, []byte("Mailbox messages from Terrable")) {
		return fmt.Errorf("bootstrap does not contain the requested Cargo binary")
	}
	return nil
}

func checkAcceptanceHash(artifactPath string) resource.CheckResourceAttrWithFunc {
	return func(actual string) error {
		contents, err := os.ReadFile(artifactPath)
		if err != nil {
			return fmt.Errorf("read generated artifact: %w", err)
		}
		hash := sha256.Sum256(contents)
		expected := base64.StdEncoding.EncodeToString(hash[:])
		if actual != expected {
			return fmt.Errorf("base64sha256 = %q, want %q", actual, expected)
		}
		return nil
	}
}

func checkAcceptanceSize(artifactPath string) resource.CheckResourceAttrWithFunc {
	return func(actual string) error {
		actualSize, err := strconv.ParseInt(actual, 10, 64)
		if err != nil {
			return fmt.Errorf("parse size %q: %w", actual, err)
		}
		info, err := os.Stat(artifactPath)
		if err != nil {
			return fmt.Errorf("inspect generated artifact: %w", err)
		}
		if actualSize != info.Size() {
			return fmt.Errorf("size = %d, want %d", actualSize, info.Size())
		}
		return nil
	}
}
