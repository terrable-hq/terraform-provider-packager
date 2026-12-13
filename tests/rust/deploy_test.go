package rust_test

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

//go:embed main.tf api/Cargo.toml api/Cargo.lock api/src
var fixture embed.FS

// Use the host's actual provider executable, Terraform and AWS provider. Capture
// what the AWS provider sends to Lambda, including how it read the local path.
func TestDeployRust(t *testing.T) {
	export := os.Getenv("PACKAGER_RUST_ZIP")
	if export == "" {
		t.Skip("set PACKAGER_RUST_ZIP to save the Lambda upload for invocation on Linux")
	}
	root := t.TempDir()
	if err := os.CopyFS(root, fixture); err != nil {
		t.Fatal(err)
	}

	// Install the provider under test from a private filesystem mirror. The
	// registry is only used to fetch the pinned AWS provider.
	mirror := filepath.Join(root, "mirror")
	const version = "0.0.1"
	binary := "terraform-provider-packager_v" + version
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	plugin := filepath.Join(mirror, "registry.terraform.io", "terrable-hq", "packager",
		version, runtime.GOOS+"_"+runtime.GOARCH, binary)
	run(t, "../..", "go", "build", "-o", plugin, ".")
	cli := filepath.Join(root, "test.tfrc")
	install := fmt.Sprintf(`
provider_installation {
  filesystem_mirror { path = %q }
  direct { include = ["hashicorp/aws"] }
}
`, filepath.ToSlash(mirror))
	if err := os.WriteFile(cli, []byte(install), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TF_CLI_CONFIG_FILE", cli)
	t.Setenv("CHECKPOINT_DISABLE", "1")

	upload := filepath.Join(root, "upload.zip")
	server := httptest.NewServer(lambdaEndpoint(t, upload))
	defer server.Close()
	t.Setenv("TF_VAR_lambda_endpoint", server.URL)
	run(t, root, "terraform", "init", "-input=false", "-no-color")
	run(t, root, "terraform", "plan", "-input=false", "-no-color", "-out=deploy.plan")
	built, err := os.ReadFile(filepath.Join(root, ".terrable", "build", "MailboxMessages.zip"))
	if err != nil {
		t.Fatal(err)
	}

	run(t, root, "terraform", "apply", "-input=false", "-no-color", "deploy.plan")
	sent, err := os.ReadFile(upload)
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) == 0 || !bytes.Equal(sent, built) {
		t.Fatal("Lambda upload differs from the ZIP built during plan")
	}
	if err := os.WriteFile(export, sent, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("Captured %d bytes from CreateFunction (SHA-256 %x)", len(sent), sha256.Sum256(sent))
}

func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}
}

// Only the Lambda control plane is stubbed. The Linux job runs the received
// bytes in the AWS runtime emulator without recompiling or fixing permissions.
func lambdaEndpoint(t *testing.T, upload string) http.Handler {
	const functions = "/2015-03-31/functions"
	const function = functions + "/MailboxMessages"
	var lock sync.Mutex
	var config map[string]any
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST " + functions:
			var create struct {
				FunctionName, Runtime, Handler, Role string
				Architectures                        []string
				Code                                 struct{ ZipFile []byte }
			}
			if err := json.NewDecoder(r.Body).Decode(&create); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if create.Runtime != "provided.al2023" || create.Handler != "bootstrap" || create.FunctionName != "MailboxMessages" {
				t.Errorf("unexpected deployment: %s %s %s", create.FunctionName, create.Runtime, create.Handler)
			}
			if arch := create.Architectures; len(arch) > 0 && (len(arch) != 1 || arch[0] != "x86_64") {
				t.Errorf("unexpected Lambda architectures: %v", arch)
			}
			if err := os.WriteFile(upload, create.Code.ZipFile, 0o600); err != nil {
				t.Error(err)
			}
			sum := sha256.Sum256(create.Code.ZipFile)
			config = map[string]any{
				"FunctionName": create.FunctionName, "Runtime": create.Runtime,
				"Handler": create.Handler, "Role": create.Role,
				"FunctionArn": "arn:aws:lambda:us-east-1:123456789012:function:MailboxMessages",
				"CodeSha256":  base64.StdEncoding.EncodeToString(sum[:]),
				"Version":     "$LATEST", "State": "Active", "LastUpdateStatus": "Successful",
				"PackageType": "Zip", "Architectures": []string{"x86_64"},
				"MemorySize": 128, "Timeout": 3,
			}
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(config)
		case "GET " + function:
			json.NewEncoder(w).Encode(map[string]any{"Configuration": config, "Code": map[string]string{"RepositoryType": "S3"}})
		case "GET " + function + "/versions":
			json.NewEncoder(w).Encode(map[string]any{"Versions": []any{config}})
		case "GET /2020-06-30/functions/MailboxMessages/code-signing-config":
			fmt.Fprint(w, "{}")
		default:
			t.Errorf("unexpected Lambda request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
}
