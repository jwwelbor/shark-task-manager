package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119Result = `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"Completed research"}}`

const b119FeatureWorkflow = `version: "1.0"
start: research
steps:
  research:
    phase: research
    action: spawn_agent
    agent: researcher
    %s    prompt: feature/research.md
    outcomes:
      pass: specification
  specification:
    phase: specification
    action: pause
`

type b119CLI struct {
	researchCLI
	recorder, report string
}

func newB119CLI(t *testing.T, binary, featureConfig string) b119CLI {
	t.Helper()
	return newB119CLIWithStatus(t, binary, featureConfig, "research")
}

func newB119CLIWithStatus(t *testing.T, binary, featureConfig, status string) b119CLI {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return newB119CLIAt(t, binary, featureConfig, root, ".", status)
}

func newB119CLIAt(t *testing.T, binary, featureConfig, root, projectPath, status string) b119CLI {
	t.Helper()
	parent := filepath.Join(root, projectPath)
	require.NoError(t, os.MkdirAll(parent, 0o700))
	c := b119CLI{researchCLI: researchCLI{binary: binary, dir: parent, dbPath: filepath.Join(parent, "fixture.db")}, recorder: t.TempDir()}
	initCC044Baseline(t, root)
	c.success(t, "admin", "init", "--non-interactive")
	c.success(t, "admin", "install-shark-data")
	b119Write(t, parent, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","observability":{"enabled":true,"capture_agent_transcripts":true}}`)
	b119Write(t, parent, "shark-data/workflow/feature.yaml", featureConfig)
	commitCC044Files(t, parent, ".sharkconfig.json")
	c.success(t, "epic", "create", "Parent fixture")
	featurePath := "docs/fixture/feature.md"
	c.success(t, "feature", "create", "E01", "Child fixture", "--status="+status, "--file="+featurePath)
	feature := models.Feature{BaseEntity: models.BaseEntity{Key: researchrig.Key, FilePath: &featurePath}}
	paths, err := research.ArtifactPaths(parent, &feature)
	require.NoError(t, err)
	c.report, err = filepath.Rel(parent, paths.Report)
	require.NoError(t, err)
	installPreflightOnlyProviders(t, c.recorder)
	t.Setenv("PATH", c.recorder+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("B119_LAUNCH_DIR", c.recorder)
	t.Setenv("B119_WORKER_REPORT", c.report)
	t.Setenv("B119_SHARK", c.binary)
	t.Setenv("B119_PARENT", c.dir)
	t.Setenv("B119_DB", c.dbPath)
	return c
}

// installPreflightOnlyProviders lets fixture runs pass local route readiness
// without depending on a provider CLI installed on the developer or CI host.
// Tests that exercise a real fake-worker dispatch replace these shims in
// recordWorkers; an unexpected dispatch fails instead of reaching the host.
func installPreflightOnlyProviders(t *testing.T, binDir string) {
	t.Helper()
	for _, name := range []string{"claude", "codex"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
			require.NoError(t, os.WriteFile(filepath.Join(binDir, name), nil, 0o600))
			continue
		}
		require.NoError(t, os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nexit 97\n"), 0o700))
	}
}

func b119Write(t *testing.T, root, relativePath, content string) {
	t.Helper()
	path := filepath.Join(root, relativePath)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// Both executable names are intercepted. A provider-selection regression can
// hit only the local recorder, which records the actual argv and cwd.
func (c b119CLI) recordWorkers(t *testing.T, payload, report, exit string) {
	t.Helper()
	t.Setenv("B119_WORKER_PAYLOAD", payload)
	t.Setenv("B119_REPORT_CONTENT", report)
	t.Setenv("B119_WORKER_EXIT", exit)
	script := `#!/bin/sh
set -eu
printf '%s\n' "${0##*/}" >> "$B119_LAUNCH_DIR/providers"
pwd -P > "$B119_LAUNCH_DIR/cwd"
if [ "${B119_RECORD_REPO:-}" = yes ]; then
    git rev-parse --show-toplevel > "$B119_LAUNCH_DIR/repo"
fi
if [ "${B119_REPLACE_WORKTREE:-}" = yes ]; then
    target=$(pwd -P)
    cd "$B119_PARENT"
    git worktree remove --force "$target"
    git worktree add --detach "$target" HEAD
    cd "$target"
    printf '%s' replacement > replacement-marker
fi
(cd "$B119_PARENT" && "$B119_SHARK" --db "$B119_DB" --json claims) > "$B119_LAUNCH_DIR/claims"
printf '%s\000' "$@" > "$B119_LAUNCH_DIR/argv"
if [ -n "$B119_REPORT_CONTENT" ]; then
    mkdir -p "$(dirname "$B119_WORKER_REPORT")"
    printf '%s' "$B119_REPORT_CONTENT" > "$B119_WORKER_REPORT"
fi
printf '%s' "$B119_WORKER_PAYLOAD"
exit "$B119_WORKER_EXIT"
`
	for _, name := range []string{"claude", "codex"} {
		b106WriteWorker(t, filepath.Join(c.recorder, name), script)
	}
}

func (c b119CLI) command(t *testing.T, args ...string) ([]byte, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.binary, append([]string{"--db", c.dbPath, "--json"}, args...)...)
	cmd.Dir = c.dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, ctx.Err())
	return out, stderr.String(), err
}

func (c b119CLI) launches(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.recorder, "providers"))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Fields(string(data))
}

type b119HistoryRow struct {
	Timestamp string
	OldStatus string `json:"old_status"`
	NewStatus string `json:"new_status"`
	Notes     string
}

func (c b119CLI) history(t *testing.T) []b119HistoryRow {
	t.Helper()
	return c.historyFor(t, researchrig.Key)
}

func (c b119CLI) historyFor(t *testing.T, key string) []b119HistoryRow {
	t.Helper()
	var result struct{ History []b119HistoryRow }
	require.NoError(t, json.Unmarshal(c.success(t, "status", "history", key), &result))
	return result.History
}

func (c b119CLI) requireFeatureStatus(t *testing.T, status string) {
	t.Helper()
	var feature struct{ Status string }
	require.NoError(t, json.Unmarshal(c.success(t, "get", researchrig.Key), &feature))
	require.Equal(t, status, feature.Status)
}

func (c b119CLI) claim(t *testing.T, key string) string {
	t.Helper()
	var claim models.EntityClaim
	require.NoError(t, json.Unmarshal(c.success(t, "claim", key, "--by", "b119-parent"), &claim))
	require.NotEmpty(t, claim.SessionID)
	return claim.SessionID
}

func (c b119CLI) resume(t *testing.T, key, runID, session string) ([]byte, string, error) {
	t.Helper()
	return c.command(t, "run", key, "--resume-run="+runID, "--session="+session)
}

func TestB119O4RunWorktreeRecovery(t *testing.T) {
	binary := b119RecordingCLI(t)
	t.Run("direct", func(t *testing.T) { checkB119Recovery(t, binary, researchrig.Key) })
	t.Run("cascade_child", func(t *testing.T) { checkB119Recovery(t, binary, "E01") })
	t.Run("replacement_before_pending_resume", func(t *testing.T) { checkB119ReplacementOnResume(t, binary) })
	t.Run("replacement_before_foreground_cleanup", func(t *testing.T) { checkB119ForegroundReplacement(t, binary) })
}

func checkB119ReplacementOnResume(t *testing.T, binary string) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	before := c.history(t)
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	c.requirePending(t, h, before)
	researchrig.Git(t, c.dir, "worktree", "remove", "--force", h.path)
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", h.path, "HEAD")
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	out, stderr, err := c.resume(t, researchrig.Key, h.runID, c.claim(t, researchrig.Key))
	require.Error(t, err, "%s", out)
	require.Contains(t, string(out)+stderr, "checkout binding mismatch")
	require.Equal(t, before, c.history(t))
	require.Equal(t, []string{"codex"}, c.launches(t))
	require.FileExists(t, filepath.Join(h.path, c.report))
	researchrig.Git(t, h.path, "rev-parse", "--show-toplevel")
}

func checkB119ForegroundReplacement(t *testing.T, binary string) {
	t.Helper()
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, binary, config)
	t.Setenv("B119_REPLACE_WORKTREE", "yes")
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	before := c.history(t)
	out, stderr, err := c.command(t, "run", researchrig.Key, "--worktree")
	require.NoError(t, err, "%s\n%s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s", out)
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "checkout binding mismatch")
	require.Equal(t, before, c.history(t))
	require.Equal(t, []string{"codex"}, c.launches(t))
	worker := c.launchCWD(t)
	require.FileExists(t, filepath.Join(worker, "replacement-marker"))
	require.Contains(t, stderr, "keeping checkout "+worker)
	researchrig.Git(t, worker, "rev-parse", "--show-toplevel")
}

func checkB119Recovery(t *testing.T, binary, key string) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	if key == "E01" {
		c.success(t, "status", "set", key, "active", "--force", "--reason", "fixture setup")
	}
	history := c.history(t)
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, key)
	c.requirePending(t, h, history)

	out, stderr, err := c.resume(t, researchrig.Key, h.runID, h.session)
	require.Error(t, err, "%s", out)
	require.Contains(t, string(out)+stderr, "no active claim on feature "+researchrig.Key)
	c.requirePending(t, h, history)
	var parentSession string
	if key == "E01" {
		parentSession = c.claim(t, key)
		out, stderr, err := c.resume(t, researchrig.Key, h.runID, parentSession)
		require.Error(t, err, "%s", out)
		require.Contains(t, string(out)+stderr, "no active claim on feature "+researchrig.Key)
		c.requirePending(t, h, history)
	}
	session := c.claim(t, researchrig.Key)
	require.NotEqual(t, h.session, session)
	if parentSession != "" {
		out, stderr, err = c.resume(t, researchrig.Key, h.runID, parentSession)
		require.Error(t, err, "%s", out)
		require.Contains(t, string(out)+stderr, "--session does not match the active claim session on feature "+researchrig.Key)
		c.requirePending(t, h, history)
	}
	out, stderr, err = c.resume(t, researchrig.Key, h.runID, session)
	require.Error(t, err, "%s", out)
	require.Contains(t, string(out)+stderr, "research")
	c.requirePending(t, h, history)
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	c.finishRecovery(t, h, session, history)
}

type b119Handoff struct {
	runID, path, session string
}

func (c b119CLI) failedWorktreeRun(t *testing.T, key string) b119Handoff {
	t.Helper()
	out, stderr, err := c.command(t, "run", key, "--worktree")
	require.NoError(t, err, "%s\n%s", out, stderr)
	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s", out)
	require.Equal(t, "failed", result.Outcome)
	require.Contains(t, result.Error, "research")
	line := regexp.MustCompile(`worktree retained: accepted result for E01-F01 \(run ([^ )]+)\) has an outstanding research transition; checkout ([^\n]+)`).FindStringSubmatch(stderr)
	require.Len(t, line, 3, "%s\n%s", out, stderr)
	resume := regexp.MustCompile(`resume: shark run E01-F01 --resume-run=([^ ]+) --session=([^\n]+)`).FindStringSubmatch(stderr)
	require.Len(t, resume, 3, "%s", stderr)
	require.Equal(t, line[1], resume[1])
	require.Equal(t, "<active-session-id>", resume[2])
	require.Equal(t, line[2], c.launchCWD(t))
	return b119Handoff{runID: line[1], path: line[2], session: c.dispatchedSession(t)}
}

func (c b119CLI) dispatchedSession(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.recorder, "claims"))
	require.NoError(t, err)
	var claims []models.EntityClaim
	require.NoError(t, json.Unmarshal(data, &claims), "%s", data)
	for _, claim := range claims {
		if claim.EntityKey == researchrig.Key {
			require.NotEmpty(t, claim.SessionID)
			return claim.SessionID
		}
	}
	t.Fatalf("feature had no active lease at dispatch: %s", data)
	return ""
}

func (c b119CLI) launchCWD(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.recorder, "cwd"))
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

func (c b119CLI) requirePending(t *testing.T, h b119Handoff, history []b119HistoryRow) {
	t.Helper()
	require.Equal(t, []string{"codex"}, c.launches(t))
	require.Equal(t, history, c.history(t))
	c.requireFeatureStatus(t, "research")
	report, err := os.ReadFile(filepath.Join(h.path, c.report))
	require.NoError(t, err)
	require.Equal(t, researchrig.InvalidReport, string(report))
	dir, err := gaterun.RunDir(c.dir, h.runID)
	require.NoError(t, err)
	identity, exists, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, h.runID, identity.RunID)
	require.Equal(t, researchrig.Key, identity.EntityKey)
	require.Equal(t, "feature", identity.EntityType)
	require.Equal(t, "research", identity.SourceStatus)
	binding, err := checkout.Decode(identity.EvidenceRoot)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.Equal(t, h.path, binding.Root)
	handle, err := binding.Open(context.Background())
	require.NoError(t, err)
	require.NoError(t, handle.Close())
	result, exists, err := gaterun.ReadResult(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, b119Result, string(result))
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.NotEqual(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
	journal, err := gaterun.LockCheckoutRuns(context.Background(), c.dir, *binding)
	require.NoError(t, err)
	defer func() { require.NoError(t, journal.Close()) }()
	owner, exists, err := journal.Owner()
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, h.path, owner.Path)
}

func (c b119CLI) finishRecovery(t *testing.T, h b119Handoff, session string, before []b119HistoryRow) {
	t.Helper()
	out, stderr, err := c.resume(t, researchrig.Key, h.runID, session)
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	c.requireFeatureStatus(t, "specification")
	after := c.history(t)
	require.Len(t, after, len(before)+1)
	require.Equal(t, "specification", after[0].NewStatus)
	require.Equal(t, "research", after[0].OldStatus)
	require.NoDirExists(t, h.path)
	require.Equal(t, []string{"codex"}, c.launches(t))

	out, stderr, err = c.resume(t, researchrig.Key, h.runID, c.claim(t, researchrig.Key))
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, false)
	require.Equal(t, after, c.history(t))
	require.Equal(t, []string{"codex"}, c.launches(t))
}

func requireTransition(t *testing.T, data []byte, transitioned bool) {
	t.Helper()
	var projection struct {
		Transitioned bool   `json:"transitioned"`
		ToStatus     string `json:"to_status"`
	}
	require.NoError(t, json.Unmarshal(data, &projection), "%s", data)
	require.Equal(t, transitioned, projection.Transitioned, "%s", data)
	require.Equal(t, "specification", projection.ToStatus)
}

func b119StructuredFeatureWorkflow() string {
	return strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n    model: b119-literal\n    effort: high\n    result_contract: gate_result_v1\n    outcome_roles: {pass: success}\n", 1)
}
