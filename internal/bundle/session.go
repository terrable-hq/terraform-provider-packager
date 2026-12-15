package bundle

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sync"

	"golang.org/x/sync/singleflight"
)

// A Session lives for one provider process. Builds from other Terraform
// invocations never share mutable directories or wait on stale lock files.
type Session struct {
	installs sync.Map
	builds   singleflight.Group
}

// Close releases all private workspaces once the provider has stopped serving.
func (s *Session) Close() {
	s.installs.Range(func(k, v any) bool {
		s.installs.Delete(k)
		_ = os.RemoveAll(v.(*installation).dir)
		return true
	})
}

// Concurrent functions can use the same compiled files even with different
// ZIP names and Lambda handlers. Never cache a build across subsequent reads.
func (b builder) buildFiles(ctx context.Context, r Request) ([]File, error) {
	if r.Session == nil {
		return b.build(ctx, r)
	}
	includes := slices.Clone(r.Include)
	slices.Sort(includes)
	key := fmt.Sprintf("%q", append([]string{r.Entrypoint, r.TargetRuntime, r.WorkingDirectory, r.OutputDirectory}, includes...))
	value, err, shared := r.Session.builds.Do(key, func() (any, error) {
		return b.build(ctx, r)
	})
	if err != nil {
		return nil, err
	}
	files := value.([]File)
	if shared {
		// Each archive writer sorts the slice in place. File bytes are immutable.
		files = slices.Clone(files)
	}
	return files, nil
}
