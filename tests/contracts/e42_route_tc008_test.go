package contracts

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// TC-008 drives the built CLI, actual workflow resolution and SQLite lease.
// The only substituted processes are the selected provider executables.
func TestTC008_RunRoutePreflightThroughCLI(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, tc := range []struct{ name, provider, model, executable string }{
		{"default", "", "", "claude"},
		{"anthropic", "anthropic", "claude-model", "claude"},
		{"openai", "openai", "codex-model", "codex"},
		{"codex", "codex", "codex-model", "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := tc008Fixture(t, binary, tc.provider, tc.model)
			tc008InstallOnly(t, c, tc.executable)
			out, stderr, err := c.command(t, "run", "T-E01-F01-001")
			require.NoError(t, err, "%s %s", out, stderr)
			require.Equal(t, []string{tc.executable}, c.launches(t))
			var claims []struct {
				EntityKey string `json:"entity_key"`
			}
			data, err := os.ReadFile(filepath.Join(c.recorder, "claims"))
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(data, &claims))
			require.Len(t, claims, 1, string(data))
			require.Equal(t, "T-E01-F01-001", claims[0].EntityKey)
			require.Equal(t, 1, tc008Claims(t, db))
			c.requireLaunchArguments(t, b119Attempt{executable: tc.executable, model: tc.model})
		})
	}
}

// TC-008 partitions the executable search path for every production alias.
// A sibling-only PATH exposes a preflight that probes a different dispatcher.
func TestTC008_SiblingExecutableDoesNotSatisfySelectedRoute(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, tc := range []struct{ name, provider, selected, sibling string }{
		{"default", "", "claude", "codex"},
		{"anthropic", "anthropic", "claude", "codex"},
		{"openai", "openai", "codex", "claude"},
		{"codex", "codex", "codex", "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := tc008Fixture(t, binary, tc.provider, "route-model")
			tc008InstallOnly(t, c, tc.sibling)
			out, stderr, err := c.command(t, "run", "T-E01-F01-001")
			require.Error(t, err, "%s %s", out, stderr)
			require.Contains(t, strings.ToLower(string(out)+stderr), tc.selected)
			require.Zero(t, tc008Claims(t, db), "sibling executable cannot authorize a claim")
			require.Empty(t, c.launches(t))
		})
	}
}

// No host executables are visible: the provider observer uses shell builtins
// and invokes the built Shark binary by absolute path to inspect the live claim.
func tc008InstallOnly(t *testing.T, c b119CLI, executable string) {
	t.Helper()
	for _, name := range []string{"claude", "codex"} {
		require.NoError(t, os.Remove(filepath.Join(c.recorder, name)))
	}
	script := `#!/bin/sh
printf '%s\n' "${0##*/}" >> "$B119_LAUNCH_DIR/providers"
"$B119_SHARK" --db "$B119_DB" --json claims > "$B119_LAUNCH_DIR/claims"
printf '%s\000' "$@" > "$B119_LAUNCH_DIR/argv"
exit 7
`
	require.NoError(t, os.WriteFile(filepath.Join(c.recorder, executable), []byte(script), 0700))
	t.Setenv("PATH", c.recorder)
}

func TestTC008_BlockedRoutesBeforeClaim(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, tc := range []struct {
		name, provider, model, want string
		missing                     bool
	}{
		{"unknown", "bogus", "model", "no dispatcher configured", false},
		{"missing executable", "codex", "model", "codex", true},
		{"invalid selector", "codex", "invalid\x00model", "selector", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, db := tc008Fixture(t, binary, tc.provider, tc.model)
			c.recordWorkers(t, "", "", "7")
			if tc.missing {
				t.Setenv("PATH", t.TempDir())
			}
			out, stderr, err := c.command(t, "run", "T-E01-F01-001")
			require.Error(t, err, "%s %s", out, stderr)
			require.Contains(t, strings.ToLower(string(out)+stderr), tc.want)
			var diagnostic struct {
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(out, &diagnostic))
			for _, field := range []string{"requested_provider", "requested_model", "effective_dispatcher"} {
				require.Contains(t, diagnostic.Message, field)
			}
			require.LessOrEqual(t, len(diagnostic.Message), 4096)
			require.True(t, utf8.ValidString(diagnostic.Message))
			require.Empty(t, c.launches(t))
			require.Zero(t, tc008Claims(t, db), "no transient claim may be acquired")
		})
	}
}

func TestTC008_DryRunCredentialRouteIsSafe(t *testing.T) {
	const secret = "glpat-AbCdEf0123456789XyZ1"
	binary := b119RecordingCLI(t)
	c, db := tc008Fixture(t, binary, secret, "model")
	out, stderr, err := c.command(t, "run", "T-E01-F01-001", "--dry-run")
	require.NoError(t, err, "%s %s", out, stderr)
	var result struct {
		Outcome string `json:"outcome"`
		Stages  []struct {
			Action            string `json:"action"`
			Provider          string `json:"provider"`
			RouteAvailability string `json:"route_availability"`
			Simulated         bool   `json:"simulated"`
			WouldDispatch     bool   `json:"would_dispatch"`
			ExitCode          *int   `json:"exit_code"`
		} `json:"stages"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.Equal(t, "completed", result.Outcome)
	require.NotEmpty(t, result.Stages)
	require.Equal(t, "spawn_agent", result.Stages[0].Action)
	require.Equal(t, "<configured>", result.Stages[0].Provider)
	require.Equal(t, "not_checked", result.Stages[0].RouteAvailability)
	require.True(t, result.Stages[0].Simulated)
	require.True(t, result.Stages[0].WouldDispatch)
	require.Nil(t, result.Stages[0].ExitCode)
	require.NotContains(t, string(out)+stderr, secret)
	require.Zero(t, tc008Claims(t, db))
	require.Empty(t, c.launches(t))
	assertTC008DryRunText(t, binary, c, secret)
}

func assertTC008DryRunText(t *testing.T, binary string, c b119CLI, secret string) {
	t.Helper()
	textCmd := exec.Command(binary, "--db", c.dbPath, "run", "T-E01-F01-001", "--dry-run")
	textCmd.Dir = c.dir
	textOut, textErr := textCmd.CombinedOutput()
	require.NoError(t, textErr, string(textOut))
	require.Contains(t, string(textOut), "would dispatch")
	require.Contains(t, string(textOut), "availability=not checked")
	require.Contains(t, string(textOut), "route_availability=not_checked")
	require.Contains(t, string(textOut), "would_dispatch=true")
	require.NotContains(t, string(textOut), "exit=0")
	require.NotContains(t, string(textOut), secret)
}

func TestTC008_DryRunDefaultProviderLabel(t *testing.T) {
	binary := b119RecordingCLI(t)
	c, db := tc008Fixture(t, binary, "", "model")
	out, stderr, err := c.command(t, "run", "T-E01-F01-001", "--dry-run")
	require.NoError(t, err, "%s %s", out, stderr)
	var result struct {
		Stages []struct {
			Provider string `json:"provider"`
		} `json:"stages"`
	}
	require.NoError(t, json.Unmarshal(out, &result))
	require.NotEmpty(t, result.Stages)
	require.Equal(t, "default", result.Stages[0].Provider)
	require.Zero(t, tc008Claims(t, db))
	require.Empty(t, c.launches(t))
}

func TestTC008_PauseSkipsProviderPreflightAndClaim(t *testing.T) {
	binary := b119RecordingCLI(t)
	c, db := tc008Fixture(t, binary, "unknown", "model")
	c.success(t, "status", "set", "T-E01-F01-001", "blocked")
	out, stderr, err := c.command(t, "run", "T-E01-F01-001")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Zero(t, tc008Claims(t, db))
	require.Empty(t, c.launches(t))
}

func TestTC008_CLIDiagnosticRedactsRouteSecrets(t *testing.T) {
	const secret = "sk-test-THISISAFIXTURESECRET123"
	c, db := tc008Fixture(t, b119RecordingCLI(t), "api_key="+secret, "token="+secret)
	t.Setenv("TC008_CREDENTIAL", secret)
	out, stderr, err := c.command(t, "run", "T-E01-F01-001")
	require.Error(t, err)
	diagnostic := string(out) + stderr
	require.NotContains(t, diagnostic, secret)
	require.Contains(t, diagnostic, "redacted")
	require.Contains(t, diagnostic, "requested_provider")
	require.LessOrEqual(t, len(string(out)), 4096)
	require.Zero(t, tc008Claims(t, db))
	require.Empty(t, c.launches(t))
}

func tc008Fixture(t *testing.T, binary, provider, model string) (b119CLI, *sql.DB) {
	t.Helper()
	c := newB119CLI(t, binary, fmt.Sprintf(b119FeatureWorkflow, ""))
	c.success(t, "task", "create", "E01", "F01", "route fixture")
	c.success(t, "status", "set", "T-E01-F01-001", "development")
	path := filepath.Join(c.dir, "shark-data", "workflow", "task.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	replacement := fmt.Sprintf("    provider: %q", provider)
	if model != "" {
		replacement += fmt.Sprintf("\n    model: %q", model)
	}
	old := "    provider: anthropic\n    model: sonnet"
	require.Contains(t, string(data), old)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(data), old, replacement, 1)), 0600))
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.Exec(`CREATE TABLE tc008_claim_audit (entity_key TEXT); CREATE TRIGGER tc008_claim_insert AFTER INSERT ON entity_claims BEGIN INSERT INTO tc008_claim_audit VALUES (NEW.entity_key); END`)
	require.NoError(t, err)
	return c, db
}

func tc008Claims(t *testing.T, db *sql.DB) int {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM tc008_claim_audit`).Scan(&count))
	return count
}
