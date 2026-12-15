package bundle

import (
	"fmt"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strings"
)

// Script handlers always live at the ZIP root. Explicit local files retain their
// paths relative to that handler, independently of where dependencies are found.
func scriptFiles(req Request) ([]File, error) {
	root, err := os.OpenRoot(filepath.Dir(req.Entrypoint))
	if err != nil {
		return nil, err
	}
	defer root.Close()

	var files []File
	for _, name := range append([]string{filepath.Base(req.Entrypoint)}, req.Include...) {
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, ":\\") {
			return nil, fmt.Errorf("invalid script path %q: use a slash-separated path inside the handler directory", name)
		}
		// OpenRoot also rejects escapes through symlinks.
		info, err := root.Stat(name)
		if err != nil {
			return nil, fmt.Errorf("inspect script file %q: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("script file %q is not a regular file", name)
		}
		data, err := root.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("read script file %q: %w", name, err)
		}
		files = append(files, File{Path: name, Data: data, Mode: 0o644})
	}
	return files, nil
}

// Search from the handler through working_directory, inclusive. An absolute
// entrypoint outside that tree can only use declarations beside the handler.
func scriptDirectories(req Request) iter.Seq[string] {
	return func(yield func(string) bool) {
		dir := filepath.Dir(req.Entrypoint)
		rel, err := filepath.Rel(req.WorkingDirectory, dir)
		if err != nil || !filepath.IsLocal(rel) {
			yield(dir)
			return
		}
		for {
			if !yield(dir) || rel == "." {
				return
			}
			dir, rel = filepath.Dir(dir), filepath.Dir(rel)
		}
	}
}
