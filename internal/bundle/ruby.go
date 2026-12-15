package bundle

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func buildRuby(ctx context.Context, req Request) ([]File, error) {
	files, err := scriptFiles(req)
	if err != nil {
		return nil, err
	}
	for dir := range scriptDirectories(req) {
		gemfile := filepath.Join(dir, "Gemfile")
		if _, err := os.Stat(gemfile); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		deps, err := rubyGems(ctx, req, gemfile)
		if err != nil {
			return nil, err
		}
		return append(files, deps...), nil
	}
	return files, nil
}

// FORCE_RUBY_PLATFORM skips platform-specific gems, but some "ruby" gems
// compile C extensions from source. Reject those before RubyGems builds them.
const installRubyGems = `
%w[BUNDLE_ONLY BUNDLE_WITH BUNDLE_BIN].each { |name| ENV.delete(name) }
require "bundler"
abort "Packager requires Bundler 2.5.6 or later for isolated locks" if Gem::Version.new(Bundler::VERSION) < Gem::Version.new("2.5.6")

target = ARGV.fetch(0)
abort "expected Ruby #{target}.x, found #{RUBY_VERSION}" unless RUBY_VERSION.start_with?("#{target}.")
Gem.pre_install do |installer|
  spec = installer.spec
  abort "unsupported native gem #{spec.full_name}" unless spec.platform == "ruby" && spec.extensions.empty?
  true
end
begin
  definition = Bundler.definition(nil, Pathname.new(ARGV.fetch(1)))
  abort "custom Gemfile lock paths are unsupported" unless File.expand_path(definition.lockfile.to_s) == File.expand_path(ARGV.fetch(1))
  definition.validate_runtime!
  definition.dependencies.each do |dep|
    abort "expected a registry gem: #{dep.name}" if dep.source && !dep.source.is_a?(Bundler::Source::Rubygems)
  end
  definition.locked_gems&.specs&.each do |spec|
    abort "expected a registry gem: #{spec.name}" unless spec.source.is_a?(Bundler::Source::Rubygems)
  end
  Bundler::Installer.install(Bundler.root, definition)
rescue Bundler::BundlerError => e
  abort e.message
end
`

func rubyGems(ctx context.Context, req Request, gemfile string) ([]File, error) {
	stage, err := os.MkdirTemp(req.OutputDirectory, ".ruby-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	version := runtimeVersion(req.TargetRuntime)
	lock := gemfile + ".lock"
	install := func(destination, lockfile string, frozen bool) error {
		env := []string{
			"BUNDLE_GEMFILE=" + gemfile,
			"BUNDLE_PATH=" + destination,
			"BUNDLE_IGNORE_CONFIG=true",
			"BUNDLE_DISABLE_SHARED_GEMS=true",
			fmt.Sprintf("BUNDLE_FROZEN=%t", frozen),
			"BUNDLE_FORCE_RUBY_PLATFORM=true",
			"BUNDLE_LOCKFILE_CHECKSUMS=true",
			"BUNDLE_VERSION=system",
			"BUNDLE_WITHOUT=development:test",
		}
		_, err := runTool(ctx, filepath.Dir(gemfile), env, "ruby", "-e", installRubyGems, version, lockfile)
		return err
	}

	// Only publish the first lock after installation has checked the gems.
	// Keep the Gemfile in place so its relative references resolve normally.
	destination := filepath.Join(stage, "initial")
	var generated []byte
	if err := req.ensureLock(ctx, lock, func() ([]byte, error) {
		candidate := filepath.Join(stage, "Gemfile.lock")
		if err := install(destination, candidate, false); err != nil {
			return nil, err
		}
		generated, err = os.ReadFile(candidate)
		return generated, err
	}); err != nil {
		return nil, err
	}
	// A different process may have published its own lock during resolution.
	current, err := os.ReadFile(lock)
	if err != nil {
		return nil, err
	}
	if generated == nil || !bytes.Equal(generated, current) {
		destination = filepath.Join(stage, "frozen")
		if err := install(destination, lock, true); err != nil {
			return nil, fmt.Errorf("install pure Ruby gems for %s with Bundler using %s: %w", req.TargetRuntime, lock, err)
		}
	}

	// The runtime looks up gems under vendor/bundle/ruby/<major.minor>.0.
	// Exclude Bundler's downloads and host-specific executable wrappers.
	files, err := filesFromDirectory(destination, "vendor/bundle")
	if err != nil {
		return nil, err
	}
	base := "vendor/bundle/ruby/" + version + ".0/"
	files = slices.DeleteFunc(files, func(file File) bool {
		return !strings.HasPrefix(file.Path, base+"gems/") && !strings.HasPrefix(file.Path, base+"specifications/")
	})
	return files, nil
}
