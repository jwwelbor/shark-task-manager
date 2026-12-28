package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runSharkInProject runs the CLI as a subprocess inside a throwaway project.
func runSharkInProject(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd, out, errOut := sharkCommand(dir, args...)
	require.NoError(t, cmd.Run(), "shark %v: stdout %s stderr %s", args, out.String(), errOut.String())
	return out.String()
}

// Standalone plan is a read: the stored status, timestamps and history of a
// fresh item stay as they were, while the preview offers its first worker step
// (B136). Production workflows and the production transition validator apply.
func TestB136_StandalonePlanLeavesDatabaseUnchanged(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte("{}"), 0o600))
	runSharkInProject(t, dir, "admin", "init", "--non-interactive")

	cases := []struct{ collection, create, key string }{
		{collection: "bugs", create: "bug", key: "B001"},
		{collection: "change-cards", create: "change", key: "CC-001"},
		{collection: "tech-debt", create: "tech-debt", key: "TD-001"},
	}
	for _, tc := range cases {
		t.Run(tc.collection, func(t *testing.T) {
			runSharkInProject(t, dir, "create", tc.create, "Preview subject")
			before := runSharkInProject(t, dir, "get", tc.key, "--json")
			history := runSharkInProject(t, dir, "status", "history", tc.key, "--json")

			planned := runSharkInProject(t, dir, "plan", tc.collection)

			var resp struct {
				Action    string `json:"action"`
				EntityKey string `json:"entity_key"`
			}
			require.NoError(t, json.Unmarshal([]byte(planned), &resp), planned)
			assert.Equal(t, "spawn_agent", resp.Action)
			assert.Equal(t, tc.key, resp.EntityKey)
			assert.JSONEq(t, before, runSharkInProject(t, dir, "get", tc.key, "--json"))
			assert.Equal(t, history, runSharkInProject(t, dir, "status", "history", tc.key, "--json"))
		})
	}
}
