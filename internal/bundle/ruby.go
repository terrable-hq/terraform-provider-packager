package bundle

import (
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
		if _, err := os.Stat(gemfile + ".lock"); err != nil {
			return nil, fmt.Errorf("Ruby dependencies need a current Gemfile.lock beside %s: %w", gemfile, err)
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
require "bundler"
require "bundler/cli"

target = ARGV.fetch(0)
abort "expected Ruby #{target}.x, found #{RUBY_VERSION}" unless RUBY_VERSION.start_with?("#{target}.")
Bundler.locked_gems.specs.each do |spec|
  abort "expected a registry gem: #{spec.name}" unless spec.source.is_a?(Bundler::Source::Rubygems)
end
Gem.pre_install do |installer|
  spec = installer.spec
  abort "unsupported native gem #{spec.full_name}" unless spec.platform == "ruby" && spec.extensions.empty?
  true
end
Bundler::CLI.start(["install", "--quiet", "--no-cache"])
`

func rubyGems(ctx context.Context, req Request, gemfile string) ([]File, error) {
	stage, err := os.MkdirTemp(req.OutputDirectory, ".ruby-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	version := runtimeVersion(req.TargetRuntime)
	env := []string{
		"BUNDLE_GEMFILE=" + gemfile,
		"BUNDLE_PATH=" + stage,
		"BUNDLE_IGNORE_CONFIG=true",
		"BUNDLE_DISABLE_SHARED_GEMS=true",
		"BUNDLE_FROZEN=true",
		"BUNDLE_FORCE_RUBY_PLATFORM=true",
		"BUNDLE_VERSION=system",
		"BUNDLE_WITHOUT=development:test",
	}
	if _, err := runTool(ctx, filepath.Dir(gemfile), env, "ruby", "-e", installRubyGems, version); err != nil {
		return nil, fmt.Errorf("install pure Ruby gems for %s with Bundler using %s.lock: %w", req.TargetRuntime, gemfile, err)
	}

	// The runtime looks up gems under vendor/bundle/ruby/<major.minor>.0.
	// Exclude Bundler's downloads and host-specific executable wrappers.
	files, err := filesFromDirectory(stage, "vendor/bundle")
	if err != nil {
		return nil, err
	}
	base := "vendor/bundle/ruby/" + version + ".0/"
	files = slices.DeleteFunc(files, func(file File) bool {
		return !strings.HasPrefix(file.Path, base+"gems/") && !strings.HasPrefix(file.Path, base+"specifications/")
	})
	return files, nil
}
