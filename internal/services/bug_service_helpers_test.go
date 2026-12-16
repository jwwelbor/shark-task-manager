package services

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func runBugResearchGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func assertBugResearchReportRejections(t *testing.T, svc *BugService, root, reportPath string) {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{}); err == nil {
		require.FailNow(t, "missing report allowed research pass")
	}
	require.NoError(t, os.WriteFile(reportPath, []byte("invalid report"), 0644))
	_, err := svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "not tracked")
	runBugResearchGit(t, root, "add", "--", "docs/plan/bugs/B001.research-report.md")
	_, err = svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.Error(t, err, "staged report is not committed")
	runBugResearchGit(t, root, "commit", "-m", "Record malformed research")
	_, err = svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "missing YAML front matter")
}

func assertBugResearchReportCommitAndIndexChecks(t *testing.T, svc *BugService, root, reportPath string) {
	t.Helper()
	ctx := context.Background()
	valid := "---\nresearch_schema: 2\nrigor: simple\ncategories: [backend]\nrelated_work: false\n---\n# Research report\n\n## Scope\nBug scope.\n\n## Research checklist\n- [x] `scope_vocabulary` — Evidence: `B001.md`.\n- [x] `affected_implementation_or_contract` — Evidence: `source.go`.\n\n## Findings\nCause found.\n\n## Decisions\nRepair the cause.\n\n## Sources\n- `source.go`\n"
	require.NoError(t, os.WriteFile(reportPath, []byte(valid), 0644))
	_, err := svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "differs from the current commit")
	runBugResearchGit(t, root, "add", "--", "docs/plan/bugs/B001.research-report.md")
	_, err = svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "index differs")
	runBugResearchGit(t, root, "commit", "-m", "Record valid research")
	require.NoError(t, os.WriteFile(reportPath, []byte(valid+"uncommitted change"), 0644))
	_, err = svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "differs from the current commit")
	require.NoError(t, os.WriteFile(reportPath, []byte(valid), 0644))
	runBugResearchGit(t, root, "update-index", "--assume-unchanged", "--", "docs/plan/bugs/B001.research-report.md")
	_, err = svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "assume-unchanged")
	runBugResearchGit(t, root, "update-index", "--no-assume-unchanged", "--", "docs/plan/bugs/B001.research-report.md")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("docs/plan/bugs/B001.research-report.md\n"), 0600))
	_, err = svc.TransitionStatus(ctx, "B001", "development", TransitionOptions{})
	require.ErrorContains(t, err, "ignored")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), nil, 0600))
}
