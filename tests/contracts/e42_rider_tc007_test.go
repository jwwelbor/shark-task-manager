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

// This executes the documented Rider commands and fail-envelope procedure in
// a linked checkout; Rider itself is a host-operated Markdown workflow.
func TestTC007_RiderPreApplyProcedure(t *testing.T) {
	for _, mode := range []string{"pass", "failed", "unavailable", "mismatch", "malformed", "duplicate", "invalid-constant", "invalid-nested", "changed-result", "unwritable"} {
		t.Run(mode, func(t *testing.T) { runTC007Helper(t, mode) })
	}
}

func runTC007Helper(t *testing.T, mode string) {
	t.Helper()
	f := prepareBugPlanApprovalFixture(t)
	installTC007Checker(t, f)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "tc007-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	worktree := filepath.Join(t.TempDir(), "worker")
	git := exec.Command("git", "-C", f.project, "worktree", "add", "--detach", worktree, "HEAD")
	data, err := git.CombinedOutput()
	require.NoError(t, err, string(data))
	tc007PrepareCandidate(t, f, worktree, mode)
	output := filepath.Join(t.TempDir(), "admission.json")
	trace := filepath.Join(t.TempDir(), "trace")
	if mode == "unwritable" {
		output = t.TempDir()
	}
	helper, err := filepath.Abs(filepath.Join("..", "..", "skills", "shark-rider", "scripts", "bug-file-preapply.sh"))
	require.NoError(t, err)
	makeDir := tc007MakeObserver(t)
	tc007InstallSharkObserver(t, f, makeDir)
	cmd := exec.Command("sh", helper, f.resultPath, output, f.baseline, worktree, "tc007-development", "B001", "fixture-session")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+makeDir+string(os.PathListSeparator)+os.Getenv("PATH"), "TC007_TRACE="+trace)
	if mode == "changed-result" {
		cmd.Env = append(cmd.Env, "TC007_MUTATE="+f.resultPath)
	}
	result, err := cmd.CombinedOutput()
	if mode == "malformed" || mode == "duplicate" || mode == "invalid-constant" || mode == "invalid-nested" || mode == "changed-result" || mode == "unwritable" {
		require.Error(t, err, string(result))
		tc007AssertPreparationError(t, f, trace, mode)
		return
	}
	require.NoError(t, err, string(result))
	recorded, _ := os.ReadFile(trace)
	if mode == "mismatch" {
		require.Equal(t, "shark:validate\n", string(recorded))
	} else {
		require.Equal(t, "shark:validate\nmake:check-file-length\n", string(recorded))
	}
	tc007AssertEnvelope(t, f.resultPath, output, mode)
	tc007ApplyAndRelease(t, f, output, worktree, trace, makeDir, mode)
	tc007AssertOutcome(t, f, mode, output)
}

func tc007PrepareCandidate(t *testing.T, f *bugPlanApprovalFixture, worktree, mode string) {
	t.Helper()
	content := "package p\n"
	if mode == "failed" || mode == "invalid-nested" {
		content = strings.Repeat(content, 501)
	}
	require.NoError(t, os.WriteFile(filepath.Join(worktree, "candidate.go"), []byte(content), 0600))
	if mode == "unavailable" {
		require.NoError(t, os.Remove(filepath.Join(worktree, "Makefile")))
	}
	f.write("pass")
	if mode == "mismatch" {
		tc007MutateBaseline(t, f)
	}
	if mode == "malformed" {
		require.NoError(t, os.WriteFile(f.resultPath, []byte("{"), 0600))
	}
	if mode == "duplicate" {
		require.NoError(t, os.WriteFile(f.resultPath, []byte(`{"kind":"final","gate_result":{"summary":"a","summary":"b"}}`), 0600))
	}
	if mode == "invalid-constant" {
		require.NoError(t, os.WriteFile(f.resultPath, []byte(`{"kind":"final","gate_result":{"count":NaN}}`), 0600))
	}
	if mode == "invalid-nested" {
		require.NoError(t, os.WriteFile(f.resultPath, []byte(`{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1}}`), 0600))
	}
}

func tc007AssertEnvelope(t *testing.T, resultPath, output, mode string) {
	t.Helper()
	original, err := os.ReadFile(resultPath)
	require.NoError(t, err)
	admitted, err := os.ReadFile(output)
	require.NoError(t, err)
	var envelope struct {
		RecommendedOutcome string `json:"recommended_outcome"`
	}
	require.NoError(t, json.Unmarshal(admitted, &envelope))
	expected := "fail"
	if mode == "pass" {
		expected = "pass"
		require.Equal(t, original, admitted)
	}
	require.Equal(t, expected, envelope.RecommendedOutcome)
}

func tc007AssertOutcome(t *testing.T, f *bugPlanApprovalFixture, mode, output string) {
	t.Helper()

	var bug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark("get", "B001"), &bug))
	target := "development"
	if mode == "pass" {
		target = "code_review"
	}
	require.Equal(t, target, bug.Status)
	notes := string(f.shark("bug", "notes", "B001"))
	require.Contains(t, notes, "deterministic_check")
	require.Contains(t, notes, "baseline="+f.baseline)
	require.Contains(t, notes, "candidate_tree=")
	if mode == "unavailable" || mode == "mismatch" {
		require.Contains(t, notes, "candidate_tree=unavailable")
	}
	if mode == "mismatch" {
		require.Contains(t, notes, "baseline mismatch")
	}
	if mode != "pass" {
		tc007AssertPersistedIdentity(t, f, output, mode)
	}
}

func tc007MutateBaseline(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	data = []byte(strings.ReplaceAll(string(data), f.baseline, strings.Repeat("a", 40)))
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
}

func tc007MakeObserver(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("make")
	require.NoError(t, err)
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf 'make:%s\\n' \"$1\" >> \"$TC007_TRACE\"\nexec \"" + path + "\" \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "make"), []byte(script), 0700))
	return dir
}

func installTC007Checker(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("..", "..", "internal", "filelength", "checker.go"))
	require.NoError(t, err)
	dest := filepath.Join(f.project, "internal", "filelength", "checker.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0700))
	require.NoError(t, os.WriteFile(dest, source, 0600))
	commitCC044Files(t, f.project, "internal/filelength/checker.go")
	cmd := exec.Command("git", "-C", f.project, "rev-parse", "HEAD")
	data, err := cmd.Output()
	require.NoError(t, err)
	f.baseline = strings.TrimSpace(string(data))
}

func tc007ApplyAndRelease(t *testing.T, f *bugPlanApprovalFixture, output, worktree, trace, dir, mode string) {
	t.Helper()
	require.Contains(t, string(f.shark("claims")), "fixture-session")
	wrapper := filepath.Join(dir, "shark")
	run := func(args ...string) {
		cmd := exec.Command(wrapper, args...)
		cmd.Dir = f.project
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "TC007_TRACE="+trace)
		data, err := cmd.CombinedOutput()
		require.NoError(t, err, string(data))
	}
	run("run", "B001", "--apply-result", output, "--run-id", "tc007-development", "--session", "fixture-session", "--workdir", worktree)
	require.Contains(t, string(f.shark("claims")), "fixture-session")
	run("release", "B001", "--session", "fixture-session")
	require.NotContains(t, string(f.shark("claims")), "fixture-session")
	traceData, err := os.ReadFile(trace)
	require.NoError(t, err)
	expected := "shark:validate\nmake:check-file-length\n"
	if mode == "mismatch" {
		expected = "shark:validate\n"
	}
	require.Equal(t, expected+"shark:run\nshark:release\n", string(traceData))
}

func tc007InstallSharkObserver(t *testing.T, f *bugPlanApprovalFixture, dir string) {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in *--validate-result*) label=validate ;; *) label=$1 ;; esac\nprintf 'shark:%s\\n' \"$label\" >> \"$TC007_TRACE\"\nif [ \"$label\" = validate ] && [ -n \"${TC007_MUTATE:-}\" ]; then\n  result=$(\"" + f.binary + "\" \"$@\" --db \"" + f.dbPath + "\" --json) || exit 1\n  printf '{}' > \"$TC007_MUTATE\"\n  printf '%s\\n' \"$result\"\nelse\n  exec \"" + f.binary + "\" \"$@\" --db \"" + f.dbPath + "\" --json\nfi\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "shark"), []byte(script), 0700))
	for _, provider := range []string{"claude", "codex"} {
		shim := "#!/bin/sh\nprintf 'reviewer\\n' >> \"$TC007_TRACE\"\nexit 97\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, provider), []byte(shim), 0700))
	}
}

func tc007AssertPreparationError(t *testing.T, f *bugPlanApprovalFixture, trace, mode string) {
	t.Helper()
	data, err := os.ReadFile(trace)
	require.NoError(t, err)
	expected := "shark:validate\nshark:release\n"
	if mode == "unwritable" {
		expected = "shark:validate\nmake:check-file-length\nshark:release\n"
	}
	require.Equal(t, expected, string(data))
	require.NotContains(t, string(f.shark("claims")), "fixture-session")
	var bug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark("get", "B001"), &bug))
	require.Equal(t, "development", bug.Status)
}

func tc007AssertPersistedIdentity(t *testing.T, f *bugPlanApprovalFixture, output, mode string) {
	t.Helper()
	data, err := os.ReadFile(output)
	require.NoError(t, err)
	var envelope struct {
		Evidence []struct {
			Kind    string `json:"kind"`
			Summary string `json:"summary"`
		} `json:"evidence"`
	}
	require.NoError(t, json.Unmarshal(data, &envelope))
	require.NotEmpty(t, envelope.Evidence)
	expected := envelope.Evidence[len(envelope.Evidence)-1].Summary
	require.Equal(t, expected, tc009ReadCheckSummary(t, f))
	require.Contains(t, expected, "baseline="+f.baseline)
	if mode == "failed" {
		require.Regexp(t, `candidate_tree=[0-9a-f]{40}([0-9a-f]{24})?\b`, expected)
	} else {
		require.Contains(t, expected, "candidate_tree=unavailable")
	}
}
