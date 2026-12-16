package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// SuppressRejectionNote is how the gate coordinator avoids a second, legacy
// rejection note next to its own structured notes. The suppressed run must
// otherwise behave identically, so the unsuppressed run is the control.
func TestEntityService_SuppressRejectionNote(t *testing.T) {
	for _, tc := range []struct {
		name      string
		suppress  bool
		wantNotes int
	}{
		{"unsuppressed backward transition writes a rejection note", false, 1},
		{"suppressed backward transition writes none", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestEntityServiceForBackward(t)
			noteRepo := &mockRejectionNoteCreator{}
			svc.SetNoteRepo(noteRepo)
			updated := false
			repo := &mockEntityRepo{
				getByKeyFn: func(context.Context, string) (models.Entity, error) {
					return &models.Epic{BaseEntity: models.BaseEntity{ID: 1, Key: "E01"}, Status: "active"}, nil
				},
				updateStatusFn: func(context.Context, int64, string) error { updated = true; return nil },
			}

			result, err := svc.TransitionStatus(context.Background(), repo, models.EntityTypeEpic, "E01", "draft",
				TransitionOptions{Reason: "reverting to planning", Agent: "gate", SuppressRejectionNote: tc.suppress},
				DefaultTransitionFeatures(), nil)

			if err != nil || result == nil || !result.Transitioned || !updated {
				t.Fatalf("transition must still apply: result=%v err=%v updated=%v", result, err, updated)
			}
			if noteRepo.callCount != tc.wantNotes {
				t.Errorf("rejection notes = %d, want %d", noteRepo.callCount, tc.wantNotes)
			}
		})
	}
}
