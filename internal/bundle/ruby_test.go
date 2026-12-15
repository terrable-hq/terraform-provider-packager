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

func TestRubyRejectMissingNearestLock(t *testing.T) {
	req := scriptRequest(t, "orders/handler.rb", "ruby3.4")
	writeSource(t, req.WorkingDirectory, "Gemfile", "")
	writeSource(t, req.WorkingDirectory, "Gemfile.lock", "")
	writeSource(t, req.WorkingDirectory, "orders/handler.rb", "")
	writeSource(t, req.WorkingDirectory, "orders/Gemfile", "")
	_, err := buildRuby(t.Context(), req)
	if err == nil || !strings.Contains(err.Error(), filepath.Join("orders", "Gemfile.lock")) {
		t.Fatalf("expected missing child lock error, got %v", err)
	}
}

func TestRubyIntegrationGems(t *testing.T) {
	if os.Getenv("PACKAGER_INTEGRATION") != "1" {
		t.Skip("set PACKAGER_INTEGRATION=1 to restore gems using Bundler")
	}
	req := scriptRequest(t, "orders/handler.rb", "ruby3.4")
	root := req.WorkingDirectory
	if err := os.CopyFS(root, os.DirFS("../../tests/lambda/ruby")); err != nil {
		t.Fatal(err)
	}
	writeSource(t, root, "orders/handler.rb", "require 'mustache'")
	writeSource(t, root, "vendor/bundle/ruby/3.4.0/gems/old/host.bundle", "stale host binary")
	const gem = "vendor/bundle/ruby/3.4.0/gems/mustache-1.1.1/lib/mustache.rb"
	build := func() []File {
		t.Helper()
		files, err := buildRuby(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		scriptContents(t, files, gem)
		for _, file := range files {
			if strings.HasSuffix(file.Path, "host.bundle") || strings.HasSuffix(file.Path, ".gem") {
				t.Fatalf("unexpected gem file %s", file.Path)
			}
		}
		return files
	}
	first := build()
	if !reflect.DeepEqual(first, build()) {
		t.Fatal("repeated gem build differs")
	}
	writeSource(t, root, "orders/Gemfile", "source 'https://rubygems.org'\ngem 'mustache', '1.0.0'")
	lock, err := os.ReadFile(filepath.Join(root, "Gemfile.lock"))
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, root, "orders/Gemfile.lock", string(lock))
	if _, err := buildRuby(t.Context(), req); err == nil || !strings.Contains(err.Error(), filepath.Join("orders", "Gemfile.lock")) {
		t.Fatalf("expected stale child lock failure, got %v", err)
	}
	req.Entrypoint = filepath.Join(root, "messages.rb")
	req.Include = []string{"lib/formatting.rb"}
	files := build()
	scriptContents(t, files, "lib/formatting.rb")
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
