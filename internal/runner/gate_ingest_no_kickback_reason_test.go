package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// A1 (B097): the parent ingestion boundary records no_kickback_reason as its
// own review note for every outcome role that carries it.
func TestIngestGateResult_PersistsNoKickbackReasonNote(t *testing.T) {
	for _, tc := range []struct {
		role    gateresult.OutcomeRole
		outcome string
		target  string
	}{
		{role: gateresult.RoleBlocked, outcome: "blocked", target: "blocked"},
		{role: gateresult.RoleHold, outcome: "hold", target: "on_hold"},
		{role: gateresult.RoleCancelled, outcome: "cancel", target: "cancelled"},
		{role: gateresult.RoleSuccess, outcome: "pass", target: "in_review"},
	} {
		t.Run(string(tc.role), func(t *testing.T) {
			sentinel := "b097-a1 " + string(tc.role) + " consultation sentinel"
			envelope := fmt.Sprintf(`{"kind":"final","recommended_outcome":%q,"evidence":[{"kind":"test_run","pointer":"artifacts/test.log"}],`+
				`"gate_result":{"schema_version":1,"summary":"gate checked","no_kickback_reason":%q,`+
				`"findings":[{"severity":"low","class_key":"c","class_statement":"s","fingerprint":"fp-a1","disposition":"fixed"}]}}`, tc.outcome, sentinel)
			notes := &fakeNoteWriter{}
			status := &fakeTransitioner{status: map[string]string{"E01-F01-001": "todo"}}
			req := baseGateIngestRequest(t, []byte(envelope))
			req.Coordinator = gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{},
				fakeStatusValidator{valid: map[string]bool{"todo": true, tc.target: true}}, status, status, &fakeLeaseReleaser{}, status)
			req.OutcomeRoles = map[string]gateresult.OutcomeRole{tc.outcome: tc.role}
			req.Outcomes = map[string]string{tc.outcome: tc.target}

			_, err := IngestGateResult(context.Background(), req)
			require.NoError(t, err)

			require.Len(t, notes.notes, 3)
			requireSingleReasonNote(t, notes.notes, 1, sentinel)
		})
	}
}

// requireSingleReasonNote asserts that only the note at index is a
// no_kickback_reason record, with its exact content and metadata keys.
func requireSingleReasonNote(t *testing.T, notes []fakeNote, index int, sentinel string) {
	t.Helper()
	var found []int
	for i, n := range notes {
		var meta map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(n.metadata), &meta))
		if meta["record_kind"] != "no_kickback_reason" {
			continue
		}
		found = append(found, i)
		require.Equal(t, models.EntityTypeTask, n.entityType)
		require.Equal(t, "E01-F01-001", n.entityKey)
		require.Equal(t, "review", n.noteType)
		require.Equal(t, "[no_kickback_reason] "+sentinel, n.content)
		for _, key := range []string{"gate", "run_id", "suboperation_id", "operation_digest", "content_digest", "parent_session"} {
			require.NotEmpty(t, meta[key], key)
		}
		for _, key := range []string{"role", "outcome_key", "evidence"} {
			require.NotContains(t, meta, key)
		}
	}
	require.Equal(t, []int{index}, found)
}
