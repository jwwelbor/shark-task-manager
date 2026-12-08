package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestActiveReviewBoundEventRequiresExactOperation(t *testing.T) {
	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", RunDir: filepath.Join(f.root, ".shark", "runs", "current")}
	event, err := f.credit(0).activeReviewBoundEvent(context.Background(), req, f.history.items[0], f.notes.items)
	require.NoError(t, err)
	require.False(t, event.unknown)
	require.False(t, event.complete, "v2 cannot clear v3 finding scope")
	original := f.notes.items[0].Content
	f.notes.items[0].Content = "tampered"
	_, err = f.credit(0).activeReviewBoundEvent(context.Background(), req, f.history.items[0], f.notes.items)
	require.ErrorContains(t, err, "provenance")
	f.notes.items[0].Content = original
	reason := gatepersist.BoundTransitionReason("code_review", "fail", f.run, strings.Repeat("0", 64))
	f.history.items[0].Notes = &reason
	_, err = f.credit(0).activeReviewBoundEvent(context.Background(), req, f.history.items[0], f.notes.items)
	require.Error(t, err)
}

func TestActiveFindingHistoryRejectsUnjoinedTransition(t *testing.T) {
	f := tc002Fixture(t)
	tc004BindSummary(t, f)
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: "B001", RunDir: filepath.Join(f.root, ".shark", "runs", "current")}
	_, err := f.credit(0).activeFindingHistory(context.Background(), req)
	require.NoError(t, err)
	f.notes.items = nil
	_, err = f.credit(0).activeFindingHistory(context.Background(), req)
	require.ErrorContains(t, err, "no ordered summary")
}

func tc004BindSummary(t *testing.T, f *creditFixture) {
	t.Helper()
	dir, err := gaterun.RunDir(f.root, f.run)
	require.NoError(t, err)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	sub := gaterun.DeriveSuboperationID(f.digest, "gate_summary", "gate_summary")
	state.AddCompletedSuboperation(sub)
	require.NoError(t, state.Save(dir))
	content := "[code_review] checked"
	hash := sha256.Sum256([]byte("gate_summary\x00gate_summary\x00review\x00" + content + `{"record_kind":"gate_summary"}`))
	var fields map[string]any
	require.NoError(t, json.Unmarshal([]byte(*f.notes.items[len(f.notes.items)-1].Metadata), &fields))
	fields["record_kind"], fields["suboperation_id"], fields["content_digest"] = "gate_summary", sub, fmt.Sprintf("%x", hash)
	metadata, err := json.Marshal(fields)
	require.NoError(t, err)
	text := string(metadata)
	note := f.notes.items[len(f.notes.items)-1]
	note.Metadata, note.Content, note.NoteType = &text, content, models.NoteType("review")
}

func TestCleanLegacySuccessRequiresCompleteFreshEvidence(t *testing.T) {
	_, req := tc001ParentCoverageFixture(t, "pass")
	require.NoError(t, verifyCleanLegacyReview(context.Background(), req))
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir))), ".shark", "angles.json")))
	require.Error(t, verifyCleanLegacyReview(context.Background(), req))
}
