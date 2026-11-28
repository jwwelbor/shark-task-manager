package services

// The advance guard protects a guarded transition against replay.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// AdvanceGuardRecorder persists consumed guarded-advance tuples.
type AdvanceGuardRecorder interface {
	WasConsumed(ctx context.Context, entityType string, entityID int64, sessionID, fromStatus, outcome string) (bool, error)
	RecordConsumed(ctx context.Context, entityType string, entityID int64, sessionID, fromStatus, outcome string) error
	// DeleteConsumed removes a consumption record. Used to compensate when
	// RecordConsumed succeeds but the guarded status update that follows it
	// fails, so a phantom consumption doesn't block a later legitimate replay.
	DeleteConsumed(ctx context.Context, entityType string, entityID int64, sessionID, fromStatus, outcome string) error
}

// AdvanceGuardTxRecorder performs the guarded-advance protocol inside a
// caller-owned transaction.
type AdvanceGuardTxRecorder interface {
	WasConsumedWithTx(ctx context.Context, tx *sql.Tx, entityType string, entityID int64, sessionID, fromStatus, outcome string) (bool, error)
	RecordConsumedWithTx(ctx context.Context, tx *sql.Tx, entityType string, entityID int64, sessionID, fromStatus, outcome string) error
}

func (s *EntityService) shouldUseAdvanceGuard(opts TransitionOptions) bool {
	return s.advanceGuardCfg.Enabled && opts.GuardAdvance
}

func (s *EntityService) enforceAdvanceGuard(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64, currentStatus string, opts TransitionOptions) error {
	if opts.ForceTerminalReopen {
		if err := s.checkTerminalReopen(currentStatus, opts); err != nil {
			return err
		}
	}
	if !s.shouldUseAdvanceGuard(opts) {
		return nil
	}
	if err := s.checkGuardedSource(currentStatus, opts); err != nil {
		return err
	}
	if opts.ForceRepeat {
		return s.checkForceRepeat(opts)
	}
	return s.checkNotConsumed(ctx, tx, entityType, entityID, currentStatus, opts)
}

// checkTerminalReopen requires the observed source to be terminal and current.
func (s *EntityService) checkTerminalReopen(currentStatus string, opts TransitionOptions) error {
	if strings.TrimSpace(opts.FromStatus) == "" {
		return ErrAdvanceGuardFromStatusRequired
	}
	fromStatus := s.workflowSvc.NormalizeStatus(strings.TrimSpace(opts.FromStatus))
	if !s.workflowSvc.IsTerminalStatus(fromStatus) {
		return ErrForceTerminalReopenSourceNotTerminal
	}
	if !strings.EqualFold(fromStatus, s.workflowSvc.NormalizeStatus(currentStatus)) {
		return ErrAdvanceGuardStaleFromStatus
	}
	return nil
}

// checkGuardedSource requires a session and the current source status.
func (s *EntityService) checkGuardedSource(currentStatus string, opts TransitionOptions) error {
	if strings.TrimSpace(opts.SessionID) == "" {
		return ErrAdvanceGuardSessionRequired
	}
	if strings.TrimSpace(opts.FromStatus) == "" {
		return ErrAdvanceGuardFromStatusRequired
	}
	if !strings.EqualFold(s.workflowSvc.NormalizeStatus(strings.TrimSpace(opts.FromStatus)), s.workflowSvc.NormalizeStatus(currentStatus)) {
		return ErrAdvanceGuardStaleFromStatus
	}
	return nil
}

func (s *EntityService) checkForceRepeat(opts TransitionOptions) error {
	if !s.advanceGuardCfg.AllowRepeatWithForce {
		return ErrAdvanceGuardForceRepeatNotAllowed
	}
	if strings.TrimSpace(opts.Reason) == "" {
		return ErrAdvanceGuardForceRepeatReasonRequired
	}
	return nil
}

// checkNotConsumed rejects a replayed session, source and outcome tuple.
func (s *EntityService) checkNotConsumed(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64, currentStatus string, opts TransitionOptions) error {
	if s.advanceGuardRepo == nil {
		return fmt.Errorf("advance guard is enabled but no guard repository is configured")
	}
	if strings.TrimSpace(opts.Outcome) == "" {
		return fmt.Errorf("advance guard requires an outcome for guarded advances")
	}
	var consumed bool
	var err error
	if tx != nil {
		guardTx, ok := s.advanceGuardRepo.(AdvanceGuardTxRecorder)
		if !ok {
			return fmt.Errorf("transactional %s transition requires transaction-aware advance-guard repository", entityType)
		}
		consumed, err = guardTx.WasConsumedWithTx(ctx, tx, string(entityType), entityID, opts.SessionID, currentStatus, opts.Outcome)
	} else {
		consumed, err = s.advanceGuardRepo.WasConsumed(ctx, string(entityType), entityID, opts.SessionID, currentStatus, opts.Outcome)
	}
	if err != nil {
		return fmt.Errorf("advance guard check failed: %w", err)
	}
	if consumed {
		return ErrAdvanceGuardRepeatRejected
	}
	return nil
}

func (s *EntityService) recordAdvanceGuard(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64, currentStatus string, opts TransitionOptions) error {
	if !s.shouldUseAdvanceGuard(opts) || opts.ForceRepeat {
		return nil
	}
	if s.advanceGuardRepo == nil {
		return fmt.Errorf("advance guard is enabled but no guard repository is configured")
	}
	var err error
	if tx != nil {
		guardTx, ok := s.advanceGuardRepo.(AdvanceGuardTxRecorder)
		if !ok {
			return fmt.Errorf("transactional %s transition requires transaction-aware advance-guard repository", entityType)
		}
		err = guardTx.RecordConsumedWithTx(ctx, tx, string(entityType), entityID, opts.SessionID, currentStatus, opts.Outcome)
	} else {
		err = s.advanceGuardRepo.RecordConsumed(ctx, string(entityType), entityID, opts.SessionID, currentStatus, opts.Outcome)
	}
	if err != nil {
		if errors.Is(err, ErrAdvanceGuardRepeatRejected) || errors.Is(err, models.ErrAdvanceGuardAlreadyConsumed) {
			return ErrAdvanceGuardRepeatRejected
		}
		return fmt.Errorf("advance guard record failed: %w", err)
	}
	return nil
}

// compensateAdvanceGuard deletes a consumption record recorded just before a
// guarded status update that then failed, so the ledger doesn't retain a
// phantom entry for a transition that never actually applied. Best-effort:
// a failure here is logged, not propagated, since the caller is already
// returning the original CAS failure to the user.
func (s *EntityService) compensateAdvanceGuard(ctx context.Context, entityType models.EntityType, entityID int64, currentStatus string, opts TransitionOptions) {
	if s.advanceGuardRepo == nil || opts.ForceRepeat {
		return
	}
	if err := s.advanceGuardRepo.DeleteConsumed(ctx, string(entityType), entityID, opts.SessionID, currentStatus, opts.Outcome); err != nil {
		slog.Warn("failed to compensate advance guard consumption after failed status update", "entity_type", entityType, "entity_id", entityID, "error", err)
	}
}
