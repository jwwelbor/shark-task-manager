package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func tc003PathResolutionProvider(t *testing.T, primary, related string) string {
	t.Helper()
	provider := tc003GateFindingProvider(t, false, tc003LinkedLink)
	require.Contains(t, provider, "'file':'candidate.go'")
	require.Contains(t, provider, "'related_files':['impact.go']")
	changed := strings.Replace(provider, "'file':'candidate.go'", "'file':'"+primary+"'", 1)
	changed = strings.Replace(changed, "'related_files':['impact.go']", "'related_files':"+related, 1)
	return changed
}

func TestE42F03_FindingScopeRequiresResolvableGitPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, primary, related string
		want                   int
	}{
		{name: "known primary control", primary: "candidate.go", related: "[]", want: 1},
		{name: "unknown primary", primary: "unresolved-review-path.go", related: "[]", want: 0},
		{name: "unknown related", primary: "candidate.go", related: "['unresolved-review-path.go']", want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := tc004NewLifecycle(t)
			provider := tc003PathResolutionProvider(t, tc.primary, tc.related)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			first, coverage := x.run(t, "first", "fail", nil)
			require.NotEmpty(t, coverage.OperationDigest)
			x.develop(t, "path-res-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			_, _ = x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
			got := x.preview(t, "successor").CarriedCount
			require.Equal(t, tc.want, got, "unresolvable finding scope must reopen proposed credit")
			disposition, reason := "carried", ""
			if tc.want == 0 {
				disposition, reason = "fresh", "unknown finding scope in review history"
			}
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", disposition, reason)
			tc002ApplyQA(t, x, "successor", "pass", "path-res-qa")
		})
	}
}

func TestE42F03_UnresolvablePredecessorFindingRejectsForcedCarryAtAdmission(t *testing.T) {
	t.Parallel()
	x := tc004NewLifecycle(t)
	provider := tc003PathResolutionProvider(t, "candidate.go", "['unresolved-review-path.go']")
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
	first, coverage := x.run(t, "first", "fail", nil)
	x.develop(t, "rogue-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	manifest := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(manifest, x.unitManifest(t, first, coverage, "other.go"), 0600))
	rogue := strings.Replace(provider,
		"for name,units in preview['carry_units'].items():",
		"assert preview['carried_count']==0\nforced=json.loads(pathlib.Path(os.environ['TC004_FORCED_UNITS']).read_text())\nfor name,units in forced.items():", 1)
	require.NotEqual(t, provider, rogue)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(rogue), 0700))
	result := filepath.Join(t.TempDir(), "result.json")
	cmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--review-units-file", manifest, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	cmd.Env = append(os.Environ(), "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+result, "TC004_OUTCOME=pass", "TC004_DRIFT=no", "TC004_FINDING=no", "TC004_FORCED_UNITS="+manifest)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Contains(t, string(out), `"outcome": "failed"`)
	_, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	x.f.shark("claim", "B001", "--session", receipt.SessionID, "--by", "test")
	apply := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", receipt.RunID, "--session", receipt.SessionID, "--workdir", receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
	apply.Dir = x.f.project
	detail, applyErr := apply.CombinedOutput()
	require.Error(t, applyErr, string(detail))
	require.Contains(t, string(detail), "admission rejected")
	require.Contains(t, strings.ToLower(string(detail)), "carried units require a captured successor delta")
}

type tc003BoundaryCase struct {
	name, primary, related string
	prepare                func(*testing.T, *tc004Lifecycle)
}

func tc003BoundaryCases() []tc003BoundaryCase {
	return []tc003BoundaryCase{
		{name: "unchanged dependency", primary: "candidate.go", related: "['go.mod']"},
		{name: "baseline deletion", primary: "go.mod", related: "[]", prepare: tc003PrepareBaselineDeletion},
		{name: "baseline rename", primary: "scripts/check_file_length.go", related: "['scripts/moved.go']", prepare: tc003PrepareBaselineRename},
		{name: "predecessor restoration", primary: "temp.go", related: "[]", prepare: tc003PreparePredecessorRestoration},
	}
}

func tc003PrepareBaselineDeletion(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	tc007CommitRemoval(t, x.f.project, "rm", "go.mod")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","go.mod"]`), 0600))
}

func tc003PrepareBaselineRename(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	tc007CommitRemoval(t, x.f.project, "mv", "scripts/check_file_length.go", "scripts/moved.go")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","scripts/moved.go"]`), 0600))
}

func tc003PreparePredecessorRestoration(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "temp.go"), []byte("package p\n// pred only\n"), 0600))
	commitCC044Files(t, x.f.project, "temp.go")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go","temp.go"]`), 0600))
	preview := filepath.Join(t.TempDir(), "seed.json")
	result := filepath.Join(t.TempDir(), "seed-result.json")
	tc004RunProvider(t, x.f, x.tools, x.skill, x.paths, "", result, "fail", preview)
	_, seedReceipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, seedReceipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, seedReceipt.CandidateRoot) })
	x.develop(t, "seed-dev")
	tc007CommitRemoval(t, x.f.project, "rm", "temp.go")
	require.NoError(t, os.WriteFile(x.paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
}

func TestE42F03_FindingScopePreservesValidBoundaryPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range tc003BoundaryCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := tc004NewLifecycle(t)
			if tc.prepare != nil {
				tc.prepare(t, x)
			}
			provider := tc003PathResolutionProvider(t, tc.primary, tc.related)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			first, coverage := x.run(t, "first", "fail", nil)
			require.NotEmpty(t, coverage.OperationDigest)
			x.develop(t, "boundary-dev")
			require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
			_, _ = x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
			var parsed tc004Preview
			data, err := os.ReadFile(x.rounds["successor"].preview)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(data, &parsed))
			require.Equal(t, 1, parsed.CarriedCount)
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", "carried", "")
			tc002ApplyQA(t, x, "successor", "pass", "boundary-qa")
		})
	}
}
