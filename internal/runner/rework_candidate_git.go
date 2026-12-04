// Bounded, program-free Git reads for the candidate identity (B092).

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// outputBudget is shared by the concurrently drained stdout and stderr pipes.
type outputBudget struct {
	mu        sync.Mutex
	remaining int64
	exceeded  bool
}

type boundedOutput struct {
	budget *outputBudget
	data   []byte
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	b.budget.mu.Lock()
	defer b.budget.mu.Unlock()
	if int64(len(p)) > b.budget.remaining {
		b.budget.exceeded = true
		return 0, errCandidateTooLarge
	}
	b.data = append(b.data, p...)
	b.budget.remaining -= int64(len(p))
	return len(p), nil
}

// git runs a read-only Git command in the outer checkout or one of its
// repositories. No level may start the fsmonitor program or refresh an index.
func (s *candidateSnapshot) git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	command := gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	budget := &outputBudget{remaining: s.remaining}
	stdout := &boundedOutput{budget: budget}
	stderr := &boundedOutput{budget: budget}
	command.Stdout, command.Stderr = stdout, stderr
	err := command.Run()
	s.remaining = budget.remaining
	if budget.exceeded {
		err = errors.Join(err, errCandidateTooLarge)
	}
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], errors.Join(ctx.Err(), err), strings.TrimSpace(string(stderr.data)))
	}
	return stdout.data, nil
}

// runner binds git to one repository for the shared listing helpers.
func (s *candidateSnapshot) runner(ctx context.Context, dir string) bugGitRunner {
	return func(args ...string) ([]byte, error) { return s.git(ctx, dir, args...) }
}
