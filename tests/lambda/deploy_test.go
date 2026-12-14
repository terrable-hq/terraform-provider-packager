package lambda_test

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

//go:embed main.tf node rust/Cargo.toml rust/Cargo.lock rust/src
var fixture embed.FS

var handlers = map[string]struct{ runtime, handler string }{
	"NodeMessages": {"nodejs24.x", "index.handler"},
	"RustMessages": {"provided.al2023", "bootstrap"},
}

// Use the host's actual provider executable, Terraform and AWS provider. Capture
// what the AWS provider sends to Lambda, including how it read the local path.
func TestDeployLambda(t *testing.T) {
	export := os.Getenv("PACKAGER_LAMBDA_ZIPS")
	if export == "" {
		t.Skip("set PACKAGER_LAMBDA_ZIPS to save the Lambda uploads for invocation on Linux")
	}
	if err := os.MkdirAll(export, 0o755); err != nil {
		t.Fatal(err)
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

	uploads := t.TempDir()
	server := httptest.NewServer(lambdaEndpoint(t, uploads))
	defer server.Close()
	t.Setenv("TF_VAR_lambda_endpoint", server.URL)
	run(t, root, "terraform", "init", "-input=false", "-no-color")
	run(t, root, "terraform", "plan", "-input=false", "-no-color", "-out=deploy.plan")
	planned := make(map[string][]byte)
	for name := range handlers {
		built, err := os.ReadFile(filepath.Join(root, ".terrable", "build", name+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		planned[name] = built
	}

	run(t, root, "terraform", "apply", "-input=false", "-no-color", "deploy.plan")
	for name, built := range planned {
		t.Run(name, func(t *testing.T) {
			sent, err := os.ReadFile(filepath.Join(uploads, name+".zip"))
			if err != nil {
				t.Fatal(err)
			}
			if len(sent) == 0 || !bytes.Equal(sent, built) {
				t.Fatal("Lambda upload differs from the ZIP built during plan")
			}
			if err := os.WriteFile(filepath.Join(export, name+".zip"), sent, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Logf("Captured %d bytes from CreateFunction (SHA-256 %x)", len(sent), sha256.Sum256(sent))
		})
	}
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
func lambdaEndpoint(t *testing.T, uploads string) http.Handler {
	configs := make(map[string]map[string]any)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /2015-03-31/functions", func(w http.ResponseWriter, r *http.Request) {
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
		name := create.FunctionName
		want, ok := handlers[name]
		if !ok || create.Runtime != want.runtime || create.Handler != want.handler {
			t.Errorf("unexpected deployment: %s %s %s", name, create.Runtime, create.Handler)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if arch := create.Architectures; len(arch) > 0 && (len(arch) != 1 || arch[0] != "x86_64") {
			t.Errorf("unexpected Lambda architectures: %v", arch)
		}
		if err := os.WriteFile(filepath.Join(uploads, name+".zip"), create.Code.ZipFile, 0o600); err != nil {
			t.Error(err)
		}
		sum := sha256.Sum256(create.Code.ZipFile)
		configs[name] = map[string]any{
			"FunctionName": create.FunctionName, "Runtime": create.Runtime,
			"Handler": create.Handler, "Role": create.Role,
			"FunctionArn": "arn:aws:lambda:us-east-1:123456789012:function:" + name,
			"CodeSha256":  base64.StdEncoding.EncodeToString(sum[:]),
			"Version":     "$LATEST", "State": "Active", "LastUpdateStatus": "Successful",
			"PackageType": "Zip", "Architectures": []string{"x86_64"},
			"MemorySize": 128, "Timeout": 3,
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(configs[name])
	})
	mux.HandleFunc("GET /2015-03-31/functions/{name}", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"Configuration": configs[r.PathValue("name")], "Code": map[string]string{"RepositoryType": "S3"}})
	})
	mux.HandleFunc("GET /2015-03-31/functions/{name}/versions", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"Versions": []any{configs[r.PathValue("name")]}})
	})
	mux.HandleFunc("GET /2020-06-30/functions/{name}/code-signing-config", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "{}")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Lambda request: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadRequest)
	})

	// Terraform can deploy the two functions concurrently.
	var lock sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	})
}
