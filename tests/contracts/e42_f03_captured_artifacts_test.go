package contracts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC001CapturedV3EveryReviewArtifactFailsClosed(t *testing.T) {
	t.Parallel()
	t.Run("intact", func(t *testing.T) {
		x := tc004NewLifecycle(t)
		dir, _ := tc003RunDisposableReview(t, x)
		coverage, exists, err := gaterun.ReadReviewCoverage(dir)
		require.NoError(t, err)
		require.True(t, exists)
		require.NotEmpty(t, coverage.CaptureDigest)
		require.NotEmpty(t, coverage.OperationDigest)
	})
	for _, kind := range []string{"bug_review_scope", "bug_review_report", "bug_review_angles", "bug_review_decisions"} {
		t.Run(kind, func(t *testing.T) {
			foreign := tc003ForeignCapturedArtifact(t, kind)
			for _, fault := range []string{"missing", "truncated", "digest", "other-run"} {
				t.Run(fault, func(t *testing.T) { tc003CapturedArtifactFailure(t, kind, fault, foreign) })
			}
		})
	}
}

func tc003ForeignCapturedArtifact(t *testing.T, kind string) string {
	t.Helper()
	x := tc004NewLifecycle(t)
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// different captured run\n"), 0600))
	_, receipt := tc003RunDisposableReview(t, x)
	names := map[string]string{"bug_review_scope": "scope.json", "bug_review_report": "report.md", "bug_review_angles": "angles.json", "bug_review_decisions": "decisions.json"}
	data, err := os.ReadFile(filepath.Join(receipt.CandidateRoot, ".shark", names[kind]))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "foreign")
	require.NoError(t, os.WriteFile(path, data, 0600))
	return path
}

func tc003CapturedArtifactFailure(t *testing.T, kind, fault, foreign string) {
	t.Helper()
	x := tc004NewLifecycle(t)
	provider := tc003PreApplyArtifactFaultProvider(kind, fault, foreign)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
	dir, _ := tc003RunDisposableReview(t, x)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
	require.Contains(t, string(x.f.shark("next", "B001")), `"development"`)
	_, exists, err = gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, exists, "damaged captured evidence cannot fund credit")
}

func tc003RunDisposableReview(t *testing.T, x *tc004Lifecycle) (string, *gaterun.CaptureReceipt) {
	t.Helper()
	owned := t.TempDir()
	result := filepath.Join(owned, "result.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "TMPDIR="+owned, "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME=fail", "TC004_DRIFT=no", "TC004_PREVIEW=", "TC004_FINDING=yes")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	dir, receipt := tc004FindCapture(t, x.f.project)
	tc003RegisterDisposableSnapshot(t, x.f.project, owned, receipt.CandidateRoot)
	if strings.Contains(string(out), `"outcome": "failed"`) {
		x.f.shark("claim", "B001", "--session", receipt.SessionID, "--by", "test")
		retry := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", receipt.RunID, "--session", receipt.SessionID, "--workdir", receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
		retry.Dir = x.f.project
		retry.Env = append(os.Environ(), "TMPDIR="+owned)
		detail, err := retry.CombinedOutput()
		require.NoError(t, err, string(detail))
		require.Contains(t, string(detail), `"to_status": "development"`)
	}
	return dir, receipt
}

func tc003RegisterDisposableSnapshot(t *testing.T, project, owned, snapshot string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(owned)
	require.NoError(t, err)
	target, err := filepath.EvalSymlinks(snapshot)
	require.NoError(t, err)
	relative, err := filepath.Rel(root, target)
	require.NoError(t, err)
	require.NotEqual(t, ".", relative)
	require.False(t, filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)), "snapshot must be inside test-owned temp root")
	t.Cleanup(func() {
		cmd := exec.Command("git", "-C", project, "worktree", "remove", "--force", target)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	})
}

func tc003PreApplyArtifactFaultProvider(kind, fault, foreign string) string {
	setup := fmt.Sprintf("assert root.resolve().is_relative_to(pathlib.Path(os.environ['TMPDIR']).resolve())\ntarget=%q; fault=%q; foreign=pathlib.Path(%q).read_bytes()\n", kind, fault, foreign)
	patch := `if target != 'bug_review_report':
    before = {'bug_review_scope':scope_bytes,'bug_review_angles':angle,'bug_review_decisions':decision}[target]
    if fault == 'other-run':
        assert before != foreign
        replacement = foreign
    elif fault == 'truncated': replacement = b'{'
    else: replacement = before
    if target == 'bug_review_scope': scope_bytes = replacement
    elif target == 'bug_review_angles': angle = replacement
    else: decision = replacement
`
	report := `if target == 'bug_review_report':
    if fault == 'other-run':
        assert report != foreign
        report = foreign
    elif fault == 'truncated': report = b'{'
`
	finish := `if fault == 'missing':
    ref = next(ref for ref in refs if ref['kind'] == target)
    (root / ref['pointer']).unlink()
elif fault == 'digest':
    next(ref for ref in refs if ref['kind'] == target)['summary'] = 'sha256:' + '0' * 64
`
	provider := strings.Replace(tc004Provider, "hash=lambda data:", setup+patch+"hash=lambda data:", 1)
	provider = strings.Replace(provider, "refs=[", report+"refs=[", 1)
	return strings.Replace(provider, "envelope={'kind':", finish+"envelope={'kind':", 1)
}
