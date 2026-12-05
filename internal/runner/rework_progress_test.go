package runner

// TC-C04, TC-C17, TC-C18: what counts as progress on the production Run path.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixedCandidate(digest string) func(context.Context, RunOptions, checkoutPin) (string, error) {
	return func(context.Context, RunOptions, checkoutPin) (string, error) { return digest, nil }
}

func failingCandidate(context.Context, RunOptions, checkoutPin) (string, error) {
	return "", errors.New("injected identity failure")
}

func TestB092_C18_NeedsRefinementProgress(t *testing.T) {
	cycle := []string{"design", "refinement", "research", "design"}
	twice := append(append([]string{}, cycle...), "refinement", "research", "design")

	t.Run("changed reply continues", func(t *testing.T) {
		rig := newReworkRig(t, "epic", "design")
		rig.sameCandidate()
		rig.reply = func(status string, visit int) string {
			if status != "design" {
				return rig.render(status, "pass", "done")
			}
			return rig.render(status, "needs_refinement", fmt.Sprintf("finding %d", min(visit, 2)))
		}
		assert.Equal(t, "paused", rig.run().Outcome)
		assert.Equal(t, twice, rig.statuses())
	})

	t.Run("changed candidate continues", func(t *testing.T) {
		rig := newReworkRig(t, "epic", "design")
		rig.script("design", "needs_refinement")
		rig.beforeReply = func(status string, visit int) {
			if status == "design" {
				reworkWrite(t, rig.repo, "work.txt", fmt.Sprint(min(visit, 2)))
			}
		}
		assert.Equal(t, "paused", rig.run().Outcome)
		assert.Equal(t, twice, rig.statuses())
	})

	t.Run("fail is tracked apart from needs_refinement", func(t *testing.T) {
		rig := newReworkRig(t, "epic", "design")
		rig.sameCandidate()
		rig.reply = func(status string, visit int) string {
			outcome := "pass"
			if status == "design" {
				outcome = "fail"
				if visit == 1 {
					outcome = "needs_refinement"
				}
			}
			return rig.render(status, outcome, "gate finding")
		}
		result := rig.run()
		assert.Equal(t, "research", result.FinalStatus)
		assert.Equal(t, append(append([]string{}, cycle...), "research", "design"), rig.statuses())
	})
}

// The identity follows the selected checkout, never the project root.
func TestB092_C04_SelectedCheckoutDecidesProgress(t *testing.T) {
	for _, tc := range []struct {
		name         string
		editSelected bool
		dispatches   int
	}{
		{"selected checkout edits", true, 3},
		{"project root edits", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReworkRig(t, "task", "development")
			rig.workdir = reworkRepo(t)
			rig.script("development", "fail")
			rig.beforeReply = func(_ string, visit int) {
				root := rig.repo
				if tc.editSelected {
					root = rig.workdir
				}
				reworkWrite(t, root, "work.txt", fmt.Sprint(min(visit, 2)))
			}
			result := rig.run()
			assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error)
			assert.Len(t, rig.dispatched, tc.dispatches)
			assert.Equal(t, rig.workdir, rig.dispatched[0].input.WorkingDir)
		})
	}
}

func TestB092_C17_UnidentifiableCheckoutStopsAtAppliedTarget(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		arrange    func(t *testing.T, rig *reworkRig)
	}{
		{"inherited directory is not a repository", "identify repository", func(t *testing.T, _ *reworkRig) {
			t.Chdir(t.TempDir())
		}},
		{"selected checkout is missing", "could not be opened", func(t *testing.T, rig *reworkRig) {
			rig.workdir = rig.repo + "-absent"
		}},
		{"selected checkout is replaced", "was replaced", func(t *testing.T, rig *reworkRig) {
			rig.workdir = reworkRepo(t)
			rig.beforeReply = func(string, int) {
				require.NoError(t, os.Rename(rig.workdir, rig.workdir+"-moved"))
				require.NoError(t, os.Mkdir(rig.workdir, 0o755))
				reworkGit(t, rig.workdir, "init", "-q")
			}
		}},
		{"untracked file is unreadable", "permission denied", func(t *testing.T, rig *reworkRig) {
			if os.Geteuid() == 0 {
				t.Skip("root reads any file")
			}
			reworkWrite(t, rig.repo, "secret.txt", "x")
			require.NoError(t, os.Chmod(rig.repo+"/secret.txt", 0))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReworkRig(t, "task", "development")
			rig.script("development", "fail")
			tc.arrange(t, rig)

			result := rig.run()

			assert.Equal(t, "failed", result.Outcome)
			assert.Equal(t, "draft", result.FinalStatus)
			assert.Contains(t, result.Error, tc.want)
			assert.Equal(t, []string{"development"}, rig.statuses())
		})
	}
}
