package lambda_test

import (
	"bytes"
	"crypto/sha256"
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
	"time"
)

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
	cases := copyFixture(t, os.DirFS("."), root)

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
	server := httptest.NewServer(lambdaEndpoint(t, uploads, cases))
	defer server.Close()
	t.Setenv("TF_VAR_lambda_endpoint", server.URL)
	run(t, root, "terraform", "init", "-input=false", "-no-color")
	run(t, root, "terraform", "plan", "-input=false", "-no-color", "-out=deploy.plan")
	planned := plannedBundles(t, cases, run(t, root, "terraform", "show", "-json", "deploy.plan"))

	// The optional regression run intentionally makes another plan before
	// applying the first. The ordinary host matrix still needs just one apply.
	var latest map[string][]byte
	if os.Getenv("PACKAGER_TEST_OVERLAP") == "1" {
		helper := filepath.Join(root, "node", "message.js")
		file, err := os.OpenFile(helper, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteString("\nconsole.log('second build');\n")
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		run(t, root, "terraform", "plan", "-input=false", "-no-color", "-out=second.plan")
		latest = plannedBundles(t, cases, run(t, root, "terraform", "show", "-json", "second.plan"))
		if bytes.Equal(planned["NodeMessages"], latest["NodeMessages"]) {
			t.Fatal("imported file edit did not reach the package")
		}
	}
	run(t, root, "terraform", "apply", "-input=false", "-no-color", "deploy.plan")
	checkUploads(t, uploads, export, planned)
	if latest != nil {
		// A fresh state exercises CreateFunction again on the same source tree.
		run(t, root, "terraform", "workspace", "new", "latest")
		run(t, root, "terraform", "apply", "-auto-approve", "-input=false", "-no-color")
		checkUploads(t, uploads, export, latest)
	}
	// Keep the AWS state returned by the local endpoint. Terraform still
	// reads the data sources. Exit code 2 reveals a non-repeatable build.
	run(t, root, "terraform", "plan", "-detailed-exitcode", "-no-color", "-input=false", "-refresh=false")
}

func checkUploads(t *testing.T, uploads, export string, planned map[string][]byte) {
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

// Read planned data source outputs before apply, independently of the path
// layout used by Packager or the filename the AWS provider eventually opens.
func plannedBundles(t *testing.T, cases map[string]deploymentCase, raw []byte) map[string][]byte {
	t.Helper()
	var plan struct {
		Values struct {
			Outputs map[string]struct {
				Value map[string]struct {
					Handler         string `json:"handler"`
					ResolvedHandler string `json:"resolved_handler"`
					Path            string `json:"artifact_path"`
					Hash            string `json:"base64sha256"`
					Size            int64  `json:"size"`
				} `json:"value"`
			} `json:"outputs"`
		} `json:"planned_values"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	bundles := plan.Values.Outputs["bundles"].Value
	if len(bundles) != len(cases) {
		t.Fatalf("plan contains %d bundles, expected %d", len(bundles), len(cases))
	}
	planned := make(map[string][]byte)
	for name, want := range cases {
		bundle, ok := bundles[name]
		if !ok || !filepath.IsAbs(bundle.Path) {
			t.Fatalf("no absolute artifact_path planned for %s", name)
		}
		if bundle.Handler != want.Handler || bundle.ResolvedHandler != want.ExpectedHandler {
			t.Fatalf("%s: planned handler %q resolved to %q, want %q resolved to %q", name,
				bundle.Handler, bundle.ResolvedHandler, want.Handler, want.ExpectedHandler)
		}
		built, err := os.ReadFile(bundle.Path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(built)
		if bundle.Hash != base64.StdEncoding.EncodeToString(sum[:]) || bundle.Size != int64(len(built)) {
			t.Fatalf("%s: ZIP does not match planned hash and size", name)
		}
		planned[name] = built
	}
	return planned
}

func run(t *testing.T, dir, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	out, err := cmd.Output()
	t.Logf("%s %s took %s", name, args[0], time.Since(start).Round(time.Millisecond))
	if err != nil {
		t.Fatalf("%s: %v\n%s\n%s", cmd, err, out, stderr.String())
	}
	return out
}

// Only the Lambda control plane is stubbed. The Linux job runs the received
// bytes in the AWS runtime emulator without recompiling or fixing permissions.
func lambdaEndpoint(t *testing.T, uploads string, cases map[string]deploymentCase) http.Handler {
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
		want, ok := cases[name]
		if !ok || create.Runtime != want.Runtime || create.Handler != want.ExpectedHandler {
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

	// Terraform can deploy the functions concurrently.
	var lock sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	})
}
