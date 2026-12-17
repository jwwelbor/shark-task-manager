package contracts

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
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

func (c b119CLI) launchCWD(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.recorder, "cwd"))
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

func (c b119CLI) resume(t *testing.T, key, runID, session string) ([]byte, string, error) {
	t.Helper()
	return c.command(t, "run", key, "--resume-run="+runID, "--session="+session)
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
