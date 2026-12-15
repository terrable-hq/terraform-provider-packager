package bundle

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRubyExplicitFiles(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	req := scriptRequest(t, "project/orders/handler.rb", "ruby3.4")
	writeSource(t, req.WorkingDirectory, "Gemfile", "unrelated")
	req.WorkingDirectory = filepath.Join(req.WorkingDirectory, "project")
	writeSource(t, req.WorkingDirectory, "orders/handler.rb", "require_relative 'lib/totals'")
	writeSource(t, req.WorkingDirectory, "orders/lib/totals.rb", "TOTAL = 1")
	req.Include = []string{"lib/totals.rb"}
	build := func() []File {
		t.Helper()
		files, err := buildRuby(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 2 {
			t.Fatalf("got %d files, want only handler and included helper", len(files))
		}
		scriptContents(t, files, "handler.rb")
		scriptContents(t, files, "lib/totals.rb")
		return files
	}
	first := build()
	writeSource(t, req.WorkingDirectory, "orders/admin.rb", "changed")
	if !reflect.DeepEqual(first, build()) {
		t.Fatal("unrelated file affected package")
	}
	writeSource(t, req.WorkingDirectory, "orders/lib/totals.rb", "TOTAL = 2")
	if reflect.DeepEqual(first, build()) {
		t.Fatal("included helper change did not affect package")
	}
	req.Include = []string{"../shared/tax.rb"}
	if _, err := buildRuby(t.Context(), req); err == nil {
		t.Fatal("allowed an include outside the handler directory")
	}
}

func TestRubyFailedGenerationDoesNotFallBackOrPublish(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	req := scriptRequest(t, "orders/handler.rb", "ruby3.4")
	writeSource(t, req.WorkingDirectory, "Gemfile", "")
	writeSource(t, req.WorkingDirectory, "Gemfile.lock", "parent")
	writeSource(t, req.WorkingDirectory, "orders/handler.rb", "")
	writeSource(t, req.WorkingDirectory, "orders/Gemfile", "")
	_, err := buildRuby(t.Context(), req)
	if err == nil || !strings.Contains(err.Error(), filepath.Join("orders", "Gemfile.lock")) {
		t.Fatalf("expected child lock generation failure, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(req.WorkingDirectory, "orders", "Gemfile.lock")); !os.IsNotExist(err) {
		t.Fatalf("failed generation left a child lock: %v", err)
	}
}

func TestRubyIntegrationGems(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to restore gems using Bundler")
	}
	req := scriptRequest(t, "orders/handler.rb", "ruby3.4")
	root := req.WorkingDirectory
	t.Setenv("BUNDLE_ONLY", "development")
	gemfile, err := os.ReadFile("../../tests/lambda/ruby/Gemfile")
	if err != nil {
		t.Fatal(err)
	}
	manifest := string(gemfile)
	writeSource(t, root, "Gemfile", manifest)
	writeSource(t, root, "messages.rb", "require 'mustache'")
	writeSource(t, root, "lib/formatting.rb", "FORMAT = :html")
	writeSource(t, root, "orders/handler.rb", "require 'mustache'")
	writeSource(t, root, "vendor/bundle/ruby/3.4.0/gems/old/host.bundle", "stale host binary")
	lock := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		content := strings.ReplaceAll(string(data), "\r\n", "\n")
		if !strings.Contains(content, "PLATFORMS\n  ruby\n\n") {
			t.Fatalf("expected a portable Ruby lock, got %s", content)
		}
		return content
	}
	const gems = "vendor/bundle/ruby/3.4.0/gems/"
	build := func() []File {
		t.Helper()
		files, err := buildRuby(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		scriptContents(t, files, gems+"mustache-1.1.3/lib/mustache.rb")
		for _, file := range files {
			if strings.HasSuffix(file.Path, "host.bundle") || strings.HasSuffix(file.Path, ".gem") {
				t.Fatalf("unexpected gem file %s", file.Path)
			}
		}
		return files
	}
	first := build()
	parent := lock("Gemfile.lock")
	if !reflect.DeepEqual(first, build()) {
		t.Fatal("repeated gem build differs")
	}
	if _, err := os.Stat(filepath.Join(root, "orders", "Gemfile.lock")); !os.IsNotExist(err) {
		t.Fatalf("a shared Gemfile created a child lock: %v", err)
	}
	req.Entrypoint = filepath.Join(root, "messages.rb")
	req.Include = []string{"lib/formatting.rb"}
	scriptContents(t, build(), "lib/formatting.rb")

	req.Entrypoint = filepath.Join(root, "orders", "handler.rb")
	req.Include = nil
	writeSource(t, root, "orders/Gemfile", manifest+"\ngem 'rainbow', '3.1.1'\n")
	child := build()
	scriptContents(t, child, gems+"rainbow-3.1.1/lib/rainbow.rb")
	nested := lock("orders/Gemfile.lock")
	if nested == parent || !reflect.DeepEqual(child, build()) {
		t.Fatal("expected an independent, repeatable child bundle")
	}
	writeSource(t, root, "orders/Gemfile", manifest)
	if _, err := buildRuby(t.Context(), req); err == nil || !strings.Contains(err.Error(), filepath.Join("orders", "Gemfile.lock")) {
		t.Fatalf("expected stale child lock failure, got %v", err)
	}
	if lock("orders/Gemfile.lock") != nested || lock("Gemfile.lock") != parent {
		t.Fatal("changed a lock after its first successful build")
	}
}

func TestRubyIntegrationNativeGemDoesNotCreateLock(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to resolve a native gem")
	}
	req := scriptRequest(t, "handler.rb", "ruby3.4")
	writeSource(t, req.WorkingDirectory, "handler.rb", "require 'nio'")
	writeSource(t, req.WorkingDirectory, "Gemfile", "source 'https://rubygems.org'\ngem 'nio4r', '2.7.4'\n")
	if _, err := buildRuby(t.Context(), req); err == nil || !strings.Contains(err.Error(), "unsupported native gem nio4r") {
		t.Fatalf("unexpected native dependency result: %v", err)
	}
	if _, err := os.Stat(filepath.Join(req.WorkingDirectory, "Gemfile.lock")); !os.IsNotExist(err) {
		t.Fatalf("failed native build left a lock: %v", err)
	}
}

func TestRubyIntegrationRejectsNativeBuild(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to check native gem rejection")
	}
	req := scriptRequest(t, "messages.rb", "ruby3.4")
	root := req.WorkingDirectory
	marker := filepath.Join(root, "compiled")
	t.Setenv("NATIVE_MARKER", marker)
	writeSource(t, root, "messages.rb", "require 'testnative'")
	writeSource(t, root, "Gemfile", "source 'https://rubygems.org'\ngem 'testnative', '1.0'")
	writeSource(t, root, "Gemfile.lock", `GEM
  remote: https://rubygems.org/
  specs:
    testnative (1.0)

PLATFORMS
  ruby

DEPENDENCIES
  testnative (= 1.0)
`)
	// Cache a local source gem so this tests RubyGems' actual installation hook.
	writeSource(t, root, "extconf.rb", "File.write(ENV.fetch('NATIVE_MARKER'), 'ran')")
	if err := os.MkdirAll(filepath.Join(root, "vendor/cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := runTool(t.Context(), root, nil, "ruby", "-rrubygems/package", "-e", `
spec = Gem::Specification.new do |s|
  s.name = "testnative"
  s.version = "1.0"
  s.authors = ["Packager"]
  s.summary = "native test"
  s.files = s.extensions = ["extconf.rb"]
end
Gem::Package.build(spec, true, false, "vendor/cache/testnative-1.0.gem")
`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildRuby(t.Context(), req); err == nil || !strings.Contains(err.Error(), "unsupported native gem testnative") {
		t.Fatalf("missing native extension diagnostic: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("native extension build was attempted: %v", err)
	}
}

func TestRubyIntegrationRejectsCustomLock(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to check Bundler lock paths")
	}
	req := scriptRequest(t, "handler.rb", "ruby3.4")
	writeSource(t, req.WorkingDirectory, "handler.rb", "")
	// Bundler 4 lets a Gemfile override the lock destination. Older
	// versions reject the directive when evaluating the Gemfile.
	writeSource(t, req.WorkingDirectory, "Gemfile", "source 'https://rubygems.org'\nlockfile 'custom.lock'\n")
	if _, err := buildRuby(t.Context(), req); err == nil {
		t.Fatal("accepted a redirected lock")
	}
	for _, name := range []string{"custom.lock", "Gemfile.lock"} {
		if _, err := os.Stat(filepath.Join(req.WorkingDirectory, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected %s: %v", name, err)
		}
	}
}
