package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

type tc004Lifecycle struct {
	f                   *bugPlanApprovalFixture
	tools, skill, paths string
	runs                []string
	rounds              map[string]tc004Round
}

func TestTC003CapturedFindingPersistsUntilFreshPrimary(t *testing.T) {
	t.Parallel()
	x := tc004NewLifecycle(t)
	installTC003PersistentFindingProvider(t, x)
	first, firstCoverage := x.run(t, "first", "fail", nil)
	x.develop(t, "dev-first")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// partial\n"), 0600))
	second, secondCoverage := x.run(t, "partial", "fail", nil)
	x.develop(t, "dev-second")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// fresh primary\n"), 0600))
	preview := x.unitManifest(t, second, secondCoverage, "impact.go")
	third, thirdCoverage := x.run(t, "fresh", "pass", preview)
	blocked := x.preview(t, "fresh")
	require.Equal(t, 0, blocked.CarriedCount, "omitting the prior primary cannot clear its finding")
	x.qaFailure(t, "qa-fresh")
	x.develop(t, "dev-third")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// next round\n"), 0600))
	preview = x.unitManifest(t, third, thirdCoverage, "impact.go")
	_, _ = x.run(t, "after-clear", "pass", preview)
	cleared := x.preview(t, "after-clear")
	require.Equal(t, 1, cleared.CarriedCount, "complete fresh primary review clears the earlier finding")
	require.NotEmpty(t, firstCoverage.OperationDigest)
	require.NotEqual(t, first.CandidateCommit, second.CandidateCommit)
}

func installTC003PersistentFindingProvider(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	provider := strings.Replace(tc004Provider, "'file':'candidate.go'", "'file':'go.mod'", 1)
	hook := `src_candidate = (root / 'candidate.go').read_text() if (root / 'candidate.go').exists() else ''
if '// partial' in src_candidate:
    angles['a']['reviewed_files'].append('go.mod')
elif '// fresh primary' in src_candidate:
    for p in angles.values(): p['reviewed_files'].append('go.mod')
`
	provider = strings.Replace(provider, "encode=lambda value", hook+"encode=lambda value", 1)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
}

func tc004NewLifecycle(t *testing.T) *tc004Lifecycle {
	t.Helper()
	f := prepareTC001CompleteReview(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "impact.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, f.project, "other.go", "impact.go")
	tc004PauseWorkflow(t, f)
	f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// first\n"), 0600))
	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(tc004Provider), 0700))
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	return &tc004Lifecycle{f: f, tools: tools, skill: skill, paths: paths, rounds: map[string]tc004Round{}}
}

func (x *tc004Lifecycle) run(t *testing.T, label, outcome string, units []byte) (*gaterun.CaptureReceipt, *gaterun.ReviewCoverage) {
	t.Helper()
	manifest := ""
	if units != nil {
		manifest = filepath.Join(t.TempDir(), "units.json")
		require.NoError(t, os.WriteFile(manifest, units, 0600))
	}
	// Implicit capture (no paths file) accepts only a committed candidate.
	if x.paths == "" {
		commitCC044Files(t, x.f.project, "candidate.go")
	}
	result := filepath.Join(t.TempDir(), "result.json")
	preview := filepath.Join(t.TempDir(), label+".json")
	// Only the first failure emits the initial finding.
	previewArg := preview
	if label == "first" {
		previewArg = ""
	}
	tc004RunProvider(t, x.f, x.tools, x.skill, x.paths, manifest, result, outcome, previewArg)
	dir, receipt := tc004FindCapture(t, x.f.project, x.runs...)
	x.runs = append(x.runs, receipt.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(x.f.project, receipt.CandidateRoot) })
	coverage, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	x.rounds[label] = tc004Round{result: result, preview: preview, receipt: receipt}
	return receipt, coverage
}

type tc004Round struct {
	result, preview string
	receipt         *gaterun.CaptureReceipt
}

type tc004Preview struct {
	CarriedCount int `json:"carried_count"`
}

func (x *tc004Lifecycle) preview(t *testing.T, label string) tc004Preview {
	t.Helper()
	data, err := os.ReadFile(x.rounds[label].preview)
	require.NoError(t, err)
	var result tc004Preview
	require.NoError(t, json.Unmarshal(data, &result))
	return result
}
func (x *tc004Lifecycle) develop(t *testing.T, run string) {
	t.Helper()
	session := run + "-session"
	x.f.shark("claim", "B001", "--session", session, "--by", "test")
	x.f.write("pass")
	x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", run, "--session", session)
	x.f.shark("release", "B001", "--session", session)
}
func (x *tc004Lifecycle) unitManifest(t *testing.T, r *gaterun.CaptureReceipt, c *gaterun.ReviewCoverage, path string) []byte {
	t.Helper()
	u := map[string]any{"version": 2, "path": path, "obligation": "file_local", "inputs": []string{}, "dynamic_lookup": false, "predecessor_commit": r.CandidateCommit, "predecessor_run_id": r.RunID, "predecessor_operation_digest": c.OperationDigest}
	units := map[string]any{}
	for _, a := range []string{"a", "b", "c", "d", "e", "f"} {
		units[a] = []any{u}
	}
	data, err := json.Marshal(units)
	require.NoError(t, err)
	return data
}
func (x *tc004Lifecycle) qaFailure(t *testing.T, run string) {
	t.Helper()
	round := x.rounds["fresh"]
	data, err := os.ReadFile(round.result)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	env["recommended_outcome"] = "fail"
	data, err = json.Marshal(env)
	require.NoError(t, err)
	result := filepath.Join(t.TempDir(), "qa.json")
	require.NoError(t, os.WriteFile(result, data, 0600))
	session := run + "-session"
	x.f.shark("claim", "B001", "--session", session, "--by", "test")
	cmd := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", run, "--session", session, "--workdir", round.receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	x.f.shark("release", "B001", "--session", session)
}
