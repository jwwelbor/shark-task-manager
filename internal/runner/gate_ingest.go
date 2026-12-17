// This file implements T-E34-F05-004's shared GateResult ingestion boundary
// (REQ-F-005 "Rider and core-runner parity"). Both the core runner (this
// package's handleSpawnAgent, for a gate_result_v1 step) and Rider's
// `shark run <entity-key> --apply-result=...` CLI surface
// (internal/cli/commands/run_apply_result.go) call IngestGateResult with the
// same envelope bytes and the same injected gatepersist.Coordinator, so a
// parity test comparing the two callers' output is comparing two thin
// wrappers over one function rather than two independently-implemented
// pipelines that merely happen to agree today.
//
// IngestGateResult owns exactly: decoding/validating the outer
// worker-control envelope (internal/workercontrol), requiring kind: final,
// decoding/validating the nested gate_result payload
// (internal/gateresult), resolving its semantic role via the caller-supplied
// outcome_roles map (REQ-F-006, resolved per step from the workflow's
// `outcome_roles` YAML field — T-E34-F05-005 — see resultContractFor),
// resolving the configured target status for the
// recommended outcome, and delegating persistence + the guarded transition
// to internal/gatepersist.Coordinator. It never falls back to the legacy
// recommendedOutcome parser on any failure (REQ-F-006: "must not fall back
// silently").
package runner

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// GateIngestRequest binds a candidate worker-control envelope to the
// parent-observed run/entity/route context it must be validated and
// persisted against. Every non-envelope field is parent-observed, mirroring
// gatepersist.Request's own contract — none of them are derived from worker
// output.
type GateIngestRequest struct {
	// EnvelopeBytes is the worker's raw final response. The ENTIRE trimmed
	// value must be the worker-control envelope JSON object (mirroring
	// recommendedOutcome's "only a whole trimmed line/object" safety
	// property for the legacy path) — prose merely mentioning envelope-shaped
	// JSON must not be accepted.
	EnvelopeBytes []byte

	Coordinator *gatepersist.Coordinator

	ProjectRoot string
	// WorkingDir is selected by the parent dispatcher, never by worker output.
	WorkingDir   string
	EvidenceRoot string
	RunID        string
	EntityKey    string
	EntityType   models.EntityType
	SourceStatus string
	Gate         string
	Session      gatepersist.Session

	// OutcomeRoles maps each configured outcome key to its parent-owned
	// semantic role (REQ-F-006 outcome_roles). Populated by the caller from
	// the dispatched step's workflow configuration (T-E34-F05-005); an empty
	// map correctly fails closed for any recommended_outcome (no configured
	// role to validate against).
	OutcomeRoles map[string]gateresult.OutcomeRole
	// Outcomes maps each configured outcome key to its resolved target
	// status (services.NextStatusInfo.Outcomes).
	Outcomes map[string]string

	RetirementConfirmed bool

	// RunConcluded attests that the parent-owned run process itself is
	// concluding for this entity — no further IngestGateResult/Persist call
	// will follow under the currently-held claim/lease session. Threaded
	// straight through to gatepersist.Request.RunConcluded (see its doc
	// comment): T-E34-F05-003's rework gates lease release on BOTH
	// RetirementConfirmed AND RunConcluded, deliberately decoupling
	// worker-process retirement (true on every stage of a synchronous
	// multi-stage `shark run`) from "the run loop is actually done with this
	// entity" (true only on the last stage). Every caller of
	// IngestGateResult owns deciding this the same way it already decides
	// RetirementConfirmed.
	RunConcluded bool
	// ParentObservationInjected records that the host adapter appended
	// parent-owned observations after the worker returned. It is not decoded
	// from the worker envelope.
	ParentObservationInjected bool
}

// GateIngestResult reports what IngestGateResult did, for the caller's own
// diagnostics/logging and for parity comparison in tests.
type GateIngestResult struct {
	*gatepersist.Result
	OutcomeKey string
	Role       gateresult.OutcomeRole

	// Status is the T-E34-F05-004 REQ-F-005 operator status projection
	// (worker phase, nested operation, elapsed time, retirement state,
	// result location) derived from the operation-state.json Persist just
	// wrote, via the same gaterun.ProjectStatus primitive --resume-run uses
	// (T-E34-F05-002). Left nil only if the post-persist state load itself
	// fails — a diagnostics-only concern that must never turn an otherwise
	// successful ingestion into a failure.
	Status *gaterun.StatusProjection
}

// ResearchSelection identifies a parent-selected checkout root for a non-bug
// structured result.
type ResearchSelection struct {
	ResearchRoot string
	Gated        bool
}

// IngestSelectedGateResult resolves any checkout-scoped research root for a
// non-bug run and delegates to IngestGateResult.
func IngestSelectedGateResult(ctx context.Context, req GateIngestRequest, sel ResearchSelection) (*GateIngestResult, error) {
	if req.EntityType == models.EntityTypeBug {
		return IngestGateResult(ctx, req)
	}
	resolved, err := resolveSelectedEvidenceRoot(ctx, req, sel)
	if err != nil {
		return nil, fmt.Errorf("gate ingestion: %w", err)
	}
	req.EvidenceRoot = resolved
	return IngestGateResult(ctx, req)
}

func resolveSelectedEvidenceRoot(ctx context.Context, req GateIngestRequest, sel ResearchSelection) (string, error) {
	if err := gaterun.ValidateRunID(req.RunID); err != nil {
		return "", fmt.Errorf("validate run id %q: %w", req.RunID, err)
	}
	if req.Coordinator != nil && req.Coordinator.NoteReader != nil {
		notes, err := req.Coordinator.NoteReader.ListNotes(ctx, req.EntityType, req.EntityKey, []string{"review"})
		if err != nil {
			return "", fmt.Errorf("read review notes for %s: %w", req.RunID, err)
		}
		summary, exists, err := gatepersist.FindRunSummaryNote(notes, req.RunID)
		if err != nil {
			return "", fmt.Errorf("read run summary for %s: %w", req.RunID, err)
		}
		if exists {
			return verifyReplayEvidenceRoot(ctx, req, sel, summary.EvidenceRoot)
		}
	}
	return freshEvidenceRoot(ctx, req, sel)
}

func verifyReplayEvidenceRoot(ctx context.Context, req GateIngestRequest, sel ResearchSelection, storedEvidenceRoot string) (string, error) {
	if sel.ResearchRoot != "" {
		return matchExplicitEvidenceRoot(req, sel.ResearchRoot, storedEvidenceRoot)
	}
	if req.WorkingDir == "" || (!sel.Gated && storedEvidenceRoot == "") {
		return storedEvidenceRoot, nil
	}
	return matchWorkingDirEvidenceRoot(ctx, req, storedEvidenceRoot)
}

func matchExplicitEvidenceRoot(req GateIngestRequest, selected, stored string) (string, error) {
	want, err := nonParentEvidenceRoot(req.ProjectRoot, selected)
	if err != nil {
		return "", err
	}
	if stored != want {
		return "", fmt.Errorf("selected checkout conflicts with the checkout run %s is bound to", req.RunID)
	}
	return stored, nil
}

func matchWorkingDirEvidenceRoot(ctx context.Context, req GateIngestRequest, stored string) (string, error) {
	project, isParent, err := resolveCheckoutProject(ctx, req.ProjectRoot, req.WorkingDir)
	if err != nil {
		return "", err
	}
	if stored == "" {
		if !isParent {
			return "", fmt.Errorf("run %s is bound to the parent project; a selected checkout cannot be attached to it", req.RunID)
		}
		return "", nil
	}
	if isParent || project != stored {
		return "", fmt.Errorf("selected checkout conflicts with the checkout run %s is bound to", req.RunID)
	}
	return stored, nil
}

func freshEvidenceRoot(ctx context.Context, req GateIngestRequest, sel ResearchSelection) (string, error) {
	if sel.ResearchRoot != "" {
		return nonParentEvidenceRoot(req.ProjectRoot, sel.ResearchRoot)
	}
	if !sel.Gated || req.WorkingDir == "" {
		return "", nil
	}
	project, isParent, err := resolveCheckoutProject(ctx, req.ProjectRoot, req.WorkingDir)
	if err != nil || isParent {
		return "", err
	}
	return project, nil
}

func nonParentEvidenceRoot(parentProject, selected string) (string, error) {
	if parentProject == "" {
		return selected, nil
	}
	parent, err := canonicalBugProject(parentProject)
	if err != nil {
		return "", fmt.Errorf("resolve parent project: %w", err)
	}
	if selected == parent {
		return "", nil
	}
	return selected, nil
}

func resolveCheckoutProject(ctx context.Context, parentProject, workingDir string) (string, bool, error) {
	if err := ValidateBugWorkingDir(ctx, parentProject, workingDir); err != nil {
		return "", false, fmt.Errorf("research working directory: %w", err)
	}
	project, err := BugWorktreeProjectRoot(ctx, parentProject, workingDir)
	if err != nil {
		return "", false, fmt.Errorf("research working directory: %w", err)
	}
	parent, err := canonicalBugProject(parentProject)
	if err != nil {
		return "", false, fmt.Errorf("resolve parent project: %w", err)
	}
	return project, project == parent, nil
}

// IngestGateResult is the one exported ingestion boundary both execution
// paths call (REQ-F-005). It fails closed — returning an error with no
// coordinator call and no transition — on any envelope/payload/role/outcome
// validation failure, per REQ-F-006's "a gate explicitly configured for
// structured results must fail closed when the envelope is absent or
// malformed."
func IngestGateResult(ctx context.Context, req GateIngestRequest) (*GateIngestResult, error) {
	env, result, err := decodeGateEnvelope(req)
	if err != nil {
		return nil, err
	}
	role, target, err := resolveGateRoute(req, env, result)
	if err != nil {
		return nil, err
	}
	roots, err := resolveGateRoots(ctx, req)
	if err != nil {
		return nil, err
	}
	evidence, err := marshalEvidence(env.Evidence)
	if err != nil {
		return nil, fmt.Errorf("gate ingestion: encode evidence: %w", err)
	}
	persisted, err := persistGateEnvelope(ctx, req, env, result, role, target, roots, evidence)
	if err != nil {
		return nil, err
	}
	if normalizer, ok := req.Coordinator.Validator.(interface {
		NormalizeStatus(models.EntityType, string) string
	}); ok {
		persisted.ToStatus = normalizer.NormalizeStatus(req.EntityType, persisted.ToStatus)
	}
	out := &GateIngestResult{
		Result:     persisted,
		OutcomeKey: env.RecommendedOutcome,
		Role:       role,
		Status:     projectGateStatus(req, persisted),
	}
	return out, nil
}

func projectGateStatus(req GateIngestRequest, persisted *gatepersist.Result) *gaterun.StatusProjection {
	retState := gaterun.RetirementPending
	if req.RetirementConfirmed {
		retState = gaterun.RetirementRetired
	}
	pState := gaterun.PersistenceStateComplete
	if persisted.TransitionApplied {
		pState = gaterun.PersistenceStateTransitioned
	}
	return &gaterun.StatusProjection{
		RunID:            req.RunID,
		EntityKey:        req.EntityKey,
		PersistenceState: pState,
		RetirementState:  retState,
		CompletedCount:   len(persisted.CompletedSuboperations),
	}
}

// marshalEvidence encodes the outer envelope's common EvidenceRef collection
// as opaque JSON for gatepersist.Request.Evidence — gatepersist
// intentionally has no EvidenceRef type of its own (see its Request.Evidence
// doc comment), so this is the one place that shape is marshaled for it.
func marshalEvidence(evidence []workercontrol.EvidenceRef) ([]byte, error) {
	if len(evidence) == 0 {
		return nil, nil
	}
	return json.Marshal(evidence)
}

func validateWorkerHandoff(req GateIngestRequest, role gateresult.OutcomeRole, result *gateresult.GateResult) error {
	if err := gateresult.ValidateRole(role, result, req.EntityKey); err != nil {
		return fmt.Errorf("gate ingestion: validate gate_result against outcome role %q: %w", role, err)
	}
	return nil
}
