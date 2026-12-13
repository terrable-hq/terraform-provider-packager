package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"deps.dev/util/semver"
	"github.com/evanw/esbuild/pkg/api"
)

// The closest package owns the entrypoint, even when it omits engines.node.
// A workspace root or a bundled dependency may have different requirements.
func nodeEngines(entrypoint string) ([]api.Engine, error) {
	for dir := filepath.Dir(entrypoint); ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, "package.json")
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			if filepath.Dir(dir) == dir {
				return nil, nil
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		version, err := nodeVersion(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if version == "" {
			return nil, nil
		}
		return []api.Engine{{Name: api.EngineNode, Version: version}}, nil
	}
}

func nodeVersion(data []byte) (string, error) {
	var manifest struct {
		Engines map[string]json.RawMessage `json:"engines"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &manifest); err != nil {
		return "", fmt.Errorf("invalid package manifest: %w", err)
	}
	raw, ok := manifest.Engines["node"]
	if !ok {
		return "", nil
	}
	var spec *string
	if err := json.Unmarshal(raw, &spec); err != nil || spec == nil {
		return "", errors.New("engines.node must be a string containing an npm version range")
	}
	constraint, err := semver.NPM.ParseConstraint(*spec)
	if err != nil {
		return "", fmt.Errorf("invalid engines.node %q: %w", *spec, err)
	}
	minimum, err := constraint.CalculateMinVersion()
	if err != nil {
		return "", fmt.Errorf("invalid engines.node %q: %w", *spec, err)
	}
	// Wildcards and ranges with only an upper bound have no useful minimum.
	version := minimum.Canon(false)
	if version == "0.0.0" {
		return "", nil
	}
	return version, nil
}
