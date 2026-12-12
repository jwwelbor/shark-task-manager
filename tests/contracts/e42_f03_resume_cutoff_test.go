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

func TestTC002ResumeBoundarySurvivesReclaimAndQAUsesCutoff(t *testing.T) {
	t.Parallel()
	x := tc004NewLifecycle(t)
	tc002SetReworkLimit(t, x)
	_, _ = x.run(t, "first", "fail", nil)
	x.develop(t, "resume-dev-one")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// second\n"), 0600))
	second, secondCoverage := x.run(t, "second", "fail", nil)
	x.f.shark("claim", "B001", "--session", "resume-owner", "--by", "qa")
	x.f.shark("status", "resume", "B001", "--reason", "review goal clarified")
	x.f.shark("release", "B001", "--session", "resume-owner")
	x.f.shark("claim", "B001", "--session", "resume-reclaim", "--by", "qa")
	x.f.write("pass")
	x.f.shark("run", "B001", "--apply-result", x.f.resultPath, "--run-id", "resume-dev-two", "--session", "resume-reclaim")
	x.f.shark("release", "B001", "--session", "resume-reclaim")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// third\n"), 0600))
	proposal := x.unitManifest(t, second, secondCoverage, "other.go")
	fresh, freshCoverage := x.run(t, "after-resume", "pass", proposal)
	require.Zero(t, x.preview(t, "after-resume").CarriedCount)
	tc002AssertResumeReopened(t, x.rounds["after-resume"].preview)
	tc002ApplyQA(t, x, "after-resume", "fail", "first-qa")
	x.develop(t, "resume-dev-three")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// fourth\n"), 0600))
	proposal = x.unitManifest(t, fresh, freshCoverage, "other.go")
	_, _ = x.run(t, "carried", "pass", proposal)
	require.Equal(t, 1, x.preview(t, "carried").CarriedCount)
	tc002KeepFailedQAAtQA(t, x)
	tc002ApplyQA(t, x, "carried", "fail", "later-qa")
	tc002ApplyQA(t, x, "carried", "pass", "final-qa")
}

func tc002SetReworkLimit(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	path := filepath.Join(x.f.project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := strings.Replace(string(data), "steps:\n", "rework_limit: 1\nsteps:\n", 1)
	require.NotEqual(t, string(data), text)
	require.NoError(t, os.WriteFile(path, []byte(text), 0600))
}

func tc002ApplyQA(t *testing.T, x *tc004Lifecycle, label, outcome, run string) {
	t.Helper()
	round := x.rounds[label]
	data, err := os.ReadFile(round.result)
	require.NoError(t, err)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(data, &envelope))
	envelope["recommended_outcome"] = outcome
	if run == "later-qa" {
		envelope["gate_result"] = map[string]any{"schema_version": 1, "summary": "later unscoped issue", "findings": []any{map[string]any{"severity": "blocker", "class_key": "later", "class_statement": "later issue", "fingerprint": "later", "disposition": "open"}}}
	}
	data, err = json.Marshal(envelope)
	require.NoError(t, err)
	result := filepath.Join(t.TempDir(), "qa.json")
	require.NoError(t, os.WriteFile(result, data, 0600))
	x.f.shark("claim", "B001", "--session", run, "--by", "qa")
	cmd := exec.Command(x.f.binary, "run", "B001", "--apply-result", result, "--run-id", run, "--session", run, "--workdir", round.receipt.CandidateRoot, "--db", x.f.dbPath, "--json")
	cmd.Dir = x.f.project
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	x.f.shark("release", "B001", "--session", run)
}

func tc002KeepFailedQAAtQA(t *testing.T, x *tc004Lifecycle) {
	t.Helper()
	path := filepath.Join(x.f.project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	before, after, found := strings.Cut(string(data), "  qa:\n")
	require.True(t, found)
	changed := strings.Replace(after, "      fail: development", "      fail: qa", 1)
	require.NotEqual(t, after, changed)
	require.NoError(t, os.WriteFile(path, []byte(before+"  qa:\n"+changed), 0600))
}

func tc002AssertResumeReopened(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var preview struct {
		Units []struct {
			Path        string `json:"path"`
			Disposition string `json:"disposition"`
			Reason      string `json:"reason"`
		} `json:"units"`
	}
	require.NoError(t, json.Unmarshal(data, &preview))
	count := 0
	for _, unit := range preview.Units {
		if unit.Path == "other.go" {
			require.Equal(t, "fresh", unit.Disposition)
			require.Equal(t, "validated predecessor unavailable", unit.Reason)
			count++
		}
	}
	require.Equal(t, 6, count)
}
