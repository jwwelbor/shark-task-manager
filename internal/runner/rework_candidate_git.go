// Bounded, program-free Git reads for the candidate identity (B092).

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// boundedOutput fails a Git command whose output exceeds what is left of the
// snapshot's byte budget.
type boundedOutput struct {
	data  []byte
	limit int64
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if int64(len(b.data)+len(p)) > b.limit {
		return 0, errCandidateTooLarge
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// git runs a read-only Git command in the outer checkout or one of its
// repositories. No level may start the fsmonitor program or refresh an index.
func (s *candidateSnapshot) git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	command := gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	stdout := &boundedOutput{limit: s.remaining}
	stderr := &strings.Builder{}
	command.Stdout, command.Stderr = stdout, stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], errors.Join(ctx.Err(), err), strings.TrimSpace(stderr.String()))
	}
	s.remaining -= int64(len(stdout.data))
	return stdout.data, nil
}

// runner binds git to one repository for the shared listing helpers.
func (s *candidateSnapshot) runner(ctx context.Context, dir string) bugGitRunner {
	return func(args ...string) ([]byte, error) { return s.git(ctx, dir, args...) }
}
