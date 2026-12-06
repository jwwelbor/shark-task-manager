package contracts

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// This executes the documented Rider commands and fail-envelope procedure in
// a linked checkout; Rider itself is a host-operated Markdown workflow.
func TestTC007_RiderPreApplyProcedure(t *testing.T) {
	for _, mode := range []string{"pass", "failed", "unavailable", "mismatch", "malformed", "duplicate", "invalid-constant", "invalid-nested", "changed-result", "oversized-result", "fifo-result", "symlink-result", "unwritable", "null-evidence", "absent-evidence", "empty-evidence", "unicode-key", "custom", "inherited"} {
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
	expectedTree := tc009IndependentTree(t, worktree, f.baseline)
	makeDir := tc007MakeObserver(t)
	tc007InstallSharkObserver(t, f, makeDir)
	result, err := tc007RunShippedBlocks(t, f, worktree, output, trace, makeDir, mode)
	if tc007Mode(mode, "malformed", "duplicate", "invalid-constant", "invalid-nested", "changed-result", "oversized-result", "fifo-result", "symlink-result", "unwritable") {
		require.Error(t, err, string(result))
		tc007AssertPreparationError(t, f, trace, mode)
		return
	}
	require.NoError(t, err, string(result))
	tc007AssertLeaseHeldUntilExplicitRelease(t, trace)
	tc007AssertEnvelope(t, f.resultPath, output, mode)
	traceData, readErr := os.ReadFile(trace)
	require.NoError(t, readErr)
	expected := "shark:validate\nshark:read-artifact\nshark:check-file-length\n"
	if mode == "mismatch" || strings.HasSuffix(mode, "-evidence") {
		expected = "shark:validate\nshark:read-artifact\n"
	}
	require.Equal(t, expected+"shark:run\nshark:release\n", string(traceData))
	if mode == "failed" || mode == "unicode-key" {
		summary := tc009ReadSelectedCheck(t, f, "tc007-development")
		header, _, ok := strings.Cut(summary, " output=")
		require.True(t, ok, "selected check summary must contain structured output")
		require.Equal(t, fmt.Sprintf("run_id=tc007-development check=go-file-length-500 baseline=%s candidate_tree=%s outcome=fail changed_files=1", f.baseline, expectedTree), header)
	}

	tc007AssertOutcome(t, f, mode, output)
}

func tc007PrepareCandidate(t *testing.T, f *bugPlanApprovalFixture, worktree, mode string) {
	t.Helper()
	content := "package p\n"
	if mode == "inherited" {
		tc007InheritedCandidate(t, worktree)
	}
	if mode == "custom" {
		tc007InstallCustomOutcome(t, f)
	}
	if tc007Mode(mode, "failed", "invalid-nested", "unicode-key") {
		content = strings.Repeat(content, 501)
	}
	name := "candidate.go"
	if mode == "unicode-key" {
		name = "APİ_KEY.go"
	}
	require.NoError(t, os.WriteFile(filepath.Join(worktree, name), []byte(content), 0600))
	tc007PrepareEnvelope(t, f, mode)
}

func tc007PrepareEnvelope(t *testing.T, f *bugPlanApprovalFixture, mode string) {
	t.Helper()
	f.write("pass")
	if mode == "custom" {
		tc007EditEnvelope(t, f, "custom")
	}
	if strings.HasSuffix(mode, "-evidence") {
		tc007EditEnvelope(t, f, mode)
	}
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
	if tc007Mode(mode, "pass", "custom", "inherited") {
		expected = "pass"
		if mode == "custom" {
			expected = "ship"
		}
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
	if tc007Mode(mode, "pass", "custom", "inherited") {
		target = "code_review"
	}
	require.Equal(t, target, bug.Status)
	notes := string(f.shark("bug", "notes", "B001"))
	require.Contains(t, notes, "deterministic_check")
	require.Contains(t, notes, "baseline="+f.baseline)
	require.Contains(t, notes, "candidate_tree=")
	require.Contains(t, notes, "changed_files=")
	if mode == "unavailable" || mode == "mismatch" || strings.HasSuffix(mode, "-evidence") {
		require.Contains(t, notes, "candidate_tree=unavailable")
	}
	if mode == "mismatch" {
		require.Contains(t, notes, "reason=baseline_mismatch")
	}
	if mode == "unavailable" {
		require.Contains(t, notes, "reason=local_check_unavailable")
		require.NotContains(t, notes, "tc007-secret-sentinel")
	}
	if mode == "unicode-key" {
		require.Contains(t, notes, "changed_path_hex="+hex.EncodeToString([]byte("APİ_KEY.go")))
		require.NotContains(t, strings.ToLower(notes), "api_key")
	}
	if !tc007Mode(mode, "pass", "custom", "inherited") {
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

func tc007InstallSharkObserver(t *testing.T, f *bugPlanApprovalFixture, dir string) {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in *--validate-result*) label=validate ;; *review-read-artifact*) label=read-artifact ;; *check-file-length-worktree*) label=check-file-length ;; *) label=$1 ;; esac\nprintf 'shark:%s\\n' \"$label\" >> \"$TC007_TRACE\"\nif [ \"$label\" = check-file-length ] && [ \"${TC007_UNAVAILABLE:-}\" = 1 ]; then\n  echo 'password=tc007-secret-sentinel' >&2\n  exit 97\nfi\nif [ \"$label\" = validate ] && [ -n \"${TC007_MUTATE:-}\" ]; then\n  result=$(\"" + f.binary + "\" \"$@\" --db \"" + f.dbPath + "\" --json) || exit 1\n  case \"${TC007_MUTATE_MODE:-}\" in fifo-result) rm -f \"$TC007_MUTATE\"; mkfifo \"$TC007_MUTATE\" ;; symlink-result) rm -f \"$TC007_MUTATE\"; ln -s /dev/null \"$TC007_MUTATE\" ;; oversized-result) head -c 262145 /dev/zero > \"$TC007_MUTATE\" ;; *) printf '{}' > \"$TC007_MUTATE\" ;; esac\n  printf '%s\\n' \"$result\"\nelse\n  exec \"" + f.binary + "\" \"$@\" --db \"" + f.dbPath + "\" --json\nfi\n"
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
	if tc007Mode(mode, "changed-result", "oversized-result", "fifo-result", "symlink-result") {
		expected = "shark:validate\nshark:read-artifact\nshark:release\n"
	}
	if mode == "unwritable" {
		expected = "shark:validate\nshark:read-artifact\nshark:check-file-length\nshark:release\n"
	}
	require.Equal(t, expected, string(data))
	require.NotContains(t, string(f.shark("claims")), "fixture-session")
	var bug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark("get", "B001"), &bug))
	require.Equal(t, "development", bug.Status)
}

func tc007AssertLeaseHeldUntilExplicitRelease(t *testing.T, trace string) {
	t.Helper()
	readClaims := func(suffix string) []struct {
		EntityKey string `json:"entity_key"`
		SessionID string `json:"session_id"`
	} {
		data, err := os.ReadFile(trace + suffix)
		require.NoError(t, err)
		var claims []struct {
			EntityKey string `json:"entity_key"`
			SessionID string `json:"session_id"`
		}
		require.NoError(t, json.Unmarshal(data, &claims))
		return claims
	}
	before := readClaims(".claims-before")
	require.Len(t, before, 1)
	require.Equal(t, "B001", before[0].EntityKey)
	require.Equal(t, "fixture-session", before[0].SessionID)
	var release struct {
		EntityKey string `json:"entity_key"`
		Released  bool   `json:"released"`
	}
	releaseData, err := os.ReadFile(trace + ".release")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(releaseData, &release))
	require.Equal(t, "B001", release.EntityKey)
	require.True(t, release.Released)
	after := readClaims(".claims-after")
	for _, claim := range after {
		require.NotEqual(t, "B001/fixture-session", claim.EntityKey+"/"+claim.SessionID)
	}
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
	if mode == "failed" || mode == "unicode-key" {
		require.Regexp(t, `candidate_tree=[0-9a-f]{40}([0-9a-f]{24})?\b`, expected)
		require.Contains(t, expected, "changed_files=1")
	} else {
		require.Contains(t, expected, "candidate_tree=unavailable")
		require.Contains(t, expected, "changed_files=unknown")
	}
}

func tc007RunShippedBlocks(t *testing.T, f *bugPlanApprovalFixture, worker, output, trace, path, mode string) ([]byte, error) {
	t.Helper()
	rider, err := filepath.Abs(filepath.Join("..", "..", "skills", "shark-rider"))
	require.NoError(t, err)
	body, err := os.ReadFile(filepath.Join(rider, "verbs", "run.md"))
	require.NoError(t, err)
	section := strings.SplitN(string(body), "For a bug result from `development`", 2)
	require.Len(t, section, 2)
	chunks := strings.Split(section[1], "```bash")
	require.GreaterOrEqual(t, len(chunks), 3)
	pre := strings.SplitN(chunks[1], "```", 2)[0]
	apply := strings.SplitN(chunks[2], "```", 2)[0]
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	claimsBefore, releaseResult, claimsAfter := trace+".claims-before", trace+".release", trace+".claims-after"
	commands := fmt.Sprintf("%q claims --db %q --json > %q\nshark release \"$ENTITY_KEY\" --session \"$SID\" --json > %q\n%q claims --db %q --json > %q", f.binary, f.dbPath, claimsBefore, releaseResult, f.binary, f.dbPath, claimsAfter)
	cmd := exec.CommandContext(ctx, "bash", "-c", pre+"\n"+apply+"\n"+commands)
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+path+string(os.PathListSeparator)+os.Getenv("PATH"), "TC007_TRACE="+trace, "RIDER_ROOT="+rider, "RESULT_FILE="+f.resultPath, "ADMISSION_FILE="+output, "BASELINE="+f.baseline, "WORKDIR="+worker, "RUN_ID=tc007-development", "ENTITY_KEY=B001", "SID=fixture-session")
	if mode == "unavailable" {
		cmd.Env = append(cmd.Env, "TC007_UNAVAILABLE=1")
	}
	if mode == "changed-result" || mode == "oversized-result" || mode == "fifo-result" || mode == "symlink-result" {
		cmd.Env = append(cmd.Env, "TC007_MUTATE="+f.resultPath, "TC007_MUTATE_MODE="+mode)
	}
	return cmd.CombinedOutput()
}

func tc007EditEnvelope(t *testing.T, f *bugPlanApprovalFixture, mode string) {
	t.Helper()
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	var env map[string]any
	require.NoError(t, json.Unmarshal(data, &env))
	switch mode {
	case "custom":
		env["recommended_outcome"] = "ship"
	case "null-evidence":
		env["evidence"] = nil
	case "empty-evidence":
		env["evidence"] = []any{}
	case "absent-evidence":
		delete(env, "evidence")
	}
	data, err = json.Marshal(env)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
}

func tc007InstallCustomOutcome(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	path := filepath.Join(f.project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	before, tail, ok := strings.Cut(string(data), "  development:\n")
	require.True(t, ok)
	block, after, ok := strings.Cut(tail, "  draft:\n")
	require.True(t, ok)
	block = strings.Replace(block, "      pass: success", "      ship: success\n      pass: success", 1)
	block = strings.Replace(block, "      pass: code_review", "      ship: code_review\n      pass: code_review", 1)
	require.NoError(t, os.WriteFile(path, []byte(before+"  development:\n"+block+"  draft:\n"+after), 0600))
}

func tc007InheritedCandidate(t *testing.T, worker string) {
	t.Helper()
	path := filepath.Join(worker, "old.go")
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("package p\n", 501)), 0600))
	tc009Git(t, worker, nil, "add", "old.go")
	tc009Git(t, worker, nil, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-m", "oversized old candidate")
	old := tc009Git(t, worker, nil, "rev-parse", "HEAD")
	tc009Git(t, worker, nil, "reset", "--hard", "HEAD^")
	t.Setenv("CANDIDATE", old)
}

func tc007Mode(mode string, candidates ...string) bool {
	for _, candidate := range candidates {
		if candidate == mode {
			return true
		}
	}
	return false
}
