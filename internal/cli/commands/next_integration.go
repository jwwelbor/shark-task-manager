package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/integration"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// nextCaptureEpicIntegrationBase is resolveCascade's indirection hook for
// wiring the epic `active` step's cascade action to E34-F08's per-epic
// integration-run capture (REQ-F-004, spec.md "Integration with existing
// code"): the cascade action calls this once per invocation so the epic's
// IntegrationRun.BaseCommit is captured on the first feature dispatch under
// the epic. integration.CaptureBase is itself idempotent (its own doc
// comment: "every later call for the same epicKey ... is a no-op that
// returns the identical, already-persisted record"), so calling it on every
// cascade invocation for the epic — not just a synthetic "first" one — is
// both correct and simpler than tracking first-dispatch state here.
//
// Production points this at integration.CaptureBase. Tests that exercise
// unrelated cascade behavior (fan-out, question-blocking, etc.) override it
// to a no-op so they never touch a real git repository or the real
// `.shark/` directory. TC-011 (next_cascade_traversal_test.go), which
// exists specifically to prove production code calls CaptureBase, must
// leave this at its production default — overriding it there would defeat
// the point of that test.
var nextCaptureEpicIntegrationBase = integration.CaptureBase

// nextIntegrationCaptureFailureRecorder resolves the integration.NoteRecorder
// nextRecordCaptureFailureNote uses to durably surface a CaptureBase
// failure (UAT rework round 2, Finding 1). Production points this at a
// real *services.NoteService via cli.GetNoteService — the same accessor
// service_accessors.go's GetFeatureService uses to wire
// SetIntegrationNoteRecorder. CLI command tests must never touch a real
// database (.claude/rules/testing/cli-tests.md), so tests override this
// with a fake recorder instead of exercising cli.GetNoteService.
var nextIntegrationCaptureFailureRecorder = func(ctx context.Context) (integration.NoteRecorder, error) {
	return cli.GetNoteService(ctx)
}

// nextIntegrationCaptureFailureNoteExists reports whether epicKey already
// carries an open `review-finding` note for CaptureBase's own failure stage
// ("capture_base"). nextCaptureEpicIntegrationBase is invoked on every
// cascade attempt for the epic (see its own doc comment), so a persistently
// failing epic — e.g. one with no git repository — would otherwise
// accumulate a new note on every single `shark next` poll a harness makes;
// this dedupes to exactly one open note per epic per failure stage.
//
// The dedupe is scoped to `disposition=="open"` by design, not merely
// because that is the value this call site writes: if an operator (or a
// future closure workflow) ever marks that note's disposition closed while
// the underlying condition still persists, the next poll writes a fresh
// note rather than staying silent — an unresolved capture failure should
// keep re-surfacing once its prior note is no longer treated as open,
// rather than being permanently deduped away by a note that no longer
// reflects the epic's real state.
func nextIntegrationCaptureFailureNoteExists(ctx context.Context, recorder integration.NoteRecorder, epicKey string) (bool, error) {
	notes, err := recorder.ListNotes(ctx, models.EntityTypeEpic, epicKey, []string{"review-finding"})
	if err != nil {
		return false, err
	}
	for _, note := range notes {
		if note.Metadata == nil {
			continue
		}
		var meta map[string]string
		if err := json.Unmarshal([]byte(*note.Metadata), &meta); err != nil {
			continue
		}
		if meta["gate"] == "integration_capture" && meta["stage"] == "capture_base" && meta["disposition"] == "open" {
			return true, nil
		}
	}
	return false, nil
}

// nextRecordCaptureFailureNote durably records a CaptureBase failure as an
// epic-level `review-finding` note (UAT rework round 2, Finding 1),
// mirroring feature_service.go's recordIntegrationFailureNote convention
// (gate=="integration_capture") so `shark epic notes`/`shark search`
// surface both this feature's pre-dispatch and post-transition
// integration-capture failures the same way. Deduped via
// nextIntegrationCaptureFailureNoteExists.
//
// Best-effort with respect to the note write itself — a failure to resolve
// the recorder, list existing notes, or write the note is logged to
// stderr, never raised. This is safe because the note is a visibility aid,
// not the blocking mechanism: callers (resolveCascade for `shark next`,
// cascadeIntegrationGuard for `shark run` — see
// ensureEpicIntegrationBaseCaptured, run_cascade_integration_guard.go) block
// dispatch before ever calling this function's caller regardless of whether
// this note write succeeds.
//
// commandLabel identifies which dispatch surface hit the failure (e.g.
// "next" or "run") for the stderr warning prefix only; the durable note
// content and metadata are surface-agnostic; note text and metadata are
// shared and never mention which command hit the failure, so `shark epic
// notes`/`shark search` present the finding identically regardless of
// dispatch surface.
func nextRecordCaptureFailureNote(ctx context.Context, commandLabel, epicKey string, cause error) {
	recorder, err := nextIntegrationCaptureFailureRecorder(ctx)
	if err != nil || recorder == nil {
		fmt.Fprintf(os.Stderr,
			"[shark %s] warning: could not resolve a note recorder to record the integration-capture failure for epic %s: %v\n",
			commandLabel, epicKey, err)
		return
	}
	exists, err := nextIntegrationCaptureFailureNoteExists(ctx, recorder, epicKey)
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"[shark %s] warning: could not check for an existing integration-capture failure note for epic %s: %v\n",
			commandLabel, epicKey, err)
		return
	}
	if exists {
		return
	}
	content := fmt.Sprintf(
		"integration base capture failed for epic %s: %v — the epic cascade is blocked (no feature will be dispatched under this epic) until this is resolved.",
		epicKey, cause,
	)
	metadata, err := json.Marshal(map[string]string{
		"gate":             "integration_capture",
		"severity":         "critical",
		"closure_category": "reference",
		"disposition":      "open",
		"epic_key":         epicKey,
		"stage":            "capture_base",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"[shark %s] warning: could not encode the integration-capture failure note metadata for epic %s: %v\n",
			commandLabel, epicKey, err)
		return
	}
	if _, err := recorder.AddNoteWithMetadata(
		ctx, models.EntityTypeEpic, epicKey, "review-finding", content, integration.CaptureCreatedBy, string(metadata),
	); err != nil {
		fmt.Fprintf(os.Stderr,
			"[shark %s] warning: could not record the integration-capture failure note for epic %s: %v\n",
			commandLabel, epicKey, err)
	}
}

// ensureEpicIntegrationBaseCaptured is the ONE shared pre-dispatch
// integration-evidence guard for every epic cascade dispatch entrypoint
// (UAT round-3 rejection Finding 1; docs/plan/tech-debt/TD-208.md).
// `shark next`'s resolveCascade and `shark run`'s cascadeIntegrationGuard
// (run_cascade_integration_guard.go) both call this exact function rather
// than each maintaining their own capture-or-block implementation — the
// UAT's defect-class statement ("every supported cascade dispatch
// entrypoint must initialize and enforce the shared integration evidence
// precondition") is satisfied by construction: there is exactly one call
// site that can fail to block, not two independently-maintained copies that
// could drift again the way `shark run` drifted from `shark next` in round 2.
//
// nextCaptureEpicIntegrationBase is itself idempotent (see its doc comment),
// so calling it on every cascade invocation for the epic is both correct and
// simpler than tracking first-dispatch state here. On failure — of ANY
// kind, including an ordinary I/O or git error, not only a corrupt existing
// run record — this returns a non-nil error and the caller must block: no
// feature may be dispatched under this epic. A corrupt run record additionally
// gets a stderr warning (a genuinely exceptional, non-recurring state); every
// failure kind gets a durable, deduped epic-level `review-finding` note via
// nextRecordCaptureFailureNote.
func ensureEpicIntegrationBaseCaptured(ctx context.Context, commandLabel, epicKey string) error {
	if _, err := nextCaptureEpicIntegrationBase(ctx, epicKey); err != nil {
		var corruptErr *integration.CorruptRunError
		if errors.As(err, &corruptErr) {
			fmt.Fprintf(os.Stderr,
				"[shark %s] warning: epic %s has a corrupt integration-run record, not recreating it: %v\n",
				commandLabel, epicKey, err,
			)
		}
		nextRecordCaptureFailureNote(ctx, commandLabel, epicKey, err)
		return err
	}
	return nil
}
