// Package contracts exercises the public seams shared by E39 consumers.
package contracts

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// TC-308 drives the public Cobra runner over a real hierarchy instead of
// substituting the runner's child callback.  It pins the dispatch outcome
// matrix that the helper-level tests cannot observe: a blocked first child is
// parked while its independent sibling runs, in both normal and dry-run mode.
// The temporary feature workflow makes the sibling an agent-free
// advance-to-terminal action, so the normal command remains hermetic while
// still traversing the actual cascade and lease boundaries.
func TestTC308_PublicRunCascadeFallsThroughBlockedChildInNormalAndDryRun(t *testing.T) {
	installResearchPreflightProvider(t)
	for _, dryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "dry_run"}[dryRun], func(t *testing.T) {
			runPublicRunCascadeTC308(t, dryRun)
		})
	}
}

func runPublicRunCascadeTC308(t *testing.T, dryRun bool) {
	t.Helper()
	dbPath, sqlDB, projectRoot := publicRunCascadeFixtureTC308(t)
	defer sqlDB.Close()
	actionOutput := runSharkTC308(t, projectRoot, dbPath, "--json", "admin", "workflow", "show-action", "E02-F02", "research")
	if !strings.Contains(actionOutput, `"action": "advance_status"`) {
		t.Fatalf("TC-308 custom sibling action = %s, want advance_status", actionOutput)
	}

	args := []string{"--json", "run", "E02"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	output := runSharkTC308(t, projectRoot, dbPath, args...)
	assertTC308CascadeOutcome(t, output)
	assertTC308CascadeState(t, sqlDB, projectRoot, dryRun)
}

func assertTC308CascadeOutcome(t *testing.T, output string) {
	t.Helper()
	var result struct {
		EntityKey     string                  `json:"entity_key"`
		Outcome       string                  `json:"outcome"`
		QuestionBlock *services.QuestionBlock `json:"question_block"`
		Stages        []struct {
			Status string `json:"status"`
			Action string `json:"action"`
		} `json:"stages"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("TC-308 decode public cascade run: %v\n%s", err, output)
	}
	if result.EntityKey != "E02" || result.Outcome != "paused" || result.QuestionBlock != nil {
		t.Fatalf("TC-308 public cascade run = %#v question_block=%+v, want sibling-driven parent pause without the parked-child handoff\n%s", result, result.QuestionBlock, output)
	}
	if len(result.Stages) == 0 || result.Stages[0].Status != "research" || result.Stages[0].Action != "advance_status" {
		t.Fatalf("TC-308 cascade stages = %#v, want the unblocked research sibling to run after the blocked child", result.Stages)
	}
}

func assertTC308CascadeState(t *testing.T, sqlDB *sql.DB, projectRoot string, dryRun bool) {
	t.Helper()
	// T-E34-F08-008 round-3 rework (UAT Finding 1;
	// docs/plan/tech-debt/TD-208.md): this is the only test that drives
	// `shark run`'s epic cascade through the real, public `runRun` entrypoint,
	// so it catches production wiring being silently dropped. Assert the
	// integration guard in both normal and dry-run modes.
	if _, err := os.Stat(filepath.Join(projectRoot, ".shark", "integration", "E02", "run.json")); err != nil {
		t.Fatalf("TC-308 shark run epic cascade must capture the integration base before dispatching children: %v", err)
	}

	var blockedStatus, siblingStatus string
	if err := sqlDB.QueryRow("SELECT status FROM features WHERE key = 'E02-F01'").Scan(&blockedStatus); err != nil {
		t.Fatalf("TC-308 read blocked child status: %v", err)
	}
	if err := sqlDB.QueryRow("SELECT status FROM features WHERE key = 'E02-F02'").Scan(&siblingStatus); err != nil {
		t.Fatalf("TC-308 read sibling status: %v", err)
	}
	if blockedStatus != "draft" {
		t.Fatalf("TC-308 blocked child status = %q, want draft", blockedStatus)
	}
	wantSiblingStatus := map[bool]string{true: "research", false: "completed"}[dryRun]
	if siblingStatus != wantSiblingStatus {
		t.Fatalf("TC-308 sibling status = %q, want %s", siblingStatus, wantSiblingStatus)
	}
}
