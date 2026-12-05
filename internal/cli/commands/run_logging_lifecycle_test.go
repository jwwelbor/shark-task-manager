package commands

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

func TestRunLoggingRunStartAndRunEndAreCorrelated(t *testing.T) {
	const entityKey = "E07-F01-001"
	const durationMS int64 = 123
	runID := generateRunID()
	startParams := runStartParams{
		Args: []string{entityKey}, EntityKey: entityKey, EntityType: "task",
		Worktree: true, WorktreePath: "/tmp/shark-worktree/E07-F01-001", RunID: runID,
	}
	endResult := &runner.RunResult{
		EntityKey: entityKey, Outcome: "completed", FinalStatus: "completed", StagesCompleted: 1,
	}
	lines := captureLog(func() {
		emitRunStart(config.ObservabilityConfig{Enabled: true}, startParams)
		emitRunEnd(context.Background(), config.ObservabilityConfig{Enabled: true}, runID, endResult, durationMS)
	})
	events := parseLogLines(t, lines)
	start, end := requireLifecycleEvents(t, events)
	if start == nil || end == nil {
		return
	}
	assertLifecycleOrder(t, events)
	assertLifecycleRunIDs(t, start, end, runID)
	assertRunStartAttributes(t, start, entityKey)
	assertRunEndAttributes(t, end, entityKey, durationMS)
}

func requireLifecycleEvents(t *testing.T, events []map[string]interface{}) (map[string]interface{}, map[string]interface{}) {
	t.Helper()
	start, end := findEvent(events, "run.start"), findEvent(events, "run.end")
	if start == nil {
		t.Errorf("expected run.start event, got %v", events)
	}
	if end == nil {
		t.Errorf("expected run.end event, got %v", events)
	}
	return start, end
}

func assertLifecycleOrder(t *testing.T, events []map[string]interface{}) {
	t.Helper()
	startIndex, endIndex := -1, -1
	for i, event := range events {
		switch event["msg"] {
		case "run.start":
			if startIndex < 0 {
				startIndex = i
			}
		case "run.end":
			if endIndex < 0 {
				endIndex = i
			}
		}
	}
	if startIndex < 0 || endIndex < 0 || startIndex >= endIndex {
		t.Errorf("expected run.start (idx=%d) before run.end (idx=%d)", startIndex, endIndex)
	}
}

func assertLifecycleRunIDs(t *testing.T, start, end map[string]interface{}, runID string) {
	t.Helper()
	if got := start["run_id"]; got != runID {
		t.Errorf("run.start run_id = %v, want %q", got, runID)
	}
	if got := end["run_id"]; got != runID {
		t.Errorf("run.end run_id = %v, want %q", got, runID)
	}
}

func assertRunStartAttributes(t *testing.T, event map[string]interface{}, entityKey string) {
	t.Helper()
	want := map[string]interface{}{
		"command": "run", "entity_key": entityKey, "entity_type": "task",
		"dry_run": false, "worktree": true, "worktree_path": "/tmp/shark-worktree/E07-F01-001",
	}
	for key, value := range want {
		if got, ok := event[key]; !ok || got != value {
			t.Errorf("run.start[%q] = %v, want %v", key, got, value)
		}
	}
	args, ok := event["args"].([]interface{})
	if !ok || len(args) != 1 || args[0] != entityKey {
		t.Errorf("run.start args = %v, want [%q]", event["args"], entityKey)
	}
}

func assertRunEndAttributes(t *testing.T, event map[string]interface{}, entityKey string, durationMS int64) {
	t.Helper()
	if event["level"] != "INFO" {
		t.Errorf("run.end level = %v, want INFO", event["level"])
	}
	if _, exists := event["error"]; exists {
		t.Errorf("successful run.end has error attribute %v", event["error"])
	}
	want := map[string]interface{}{
		"entity_key": entityKey, "outcome": "completed", "final_status": "completed",
		"stages_completed": float64(1), "duration_ms": float64(durationMS),
	}
	for key, value := range want {
		if got, ok := event[key]; !ok || got != value {
			t.Errorf("run.end[%q] = %v, want %v", key, got, value)
		}
	}
}
