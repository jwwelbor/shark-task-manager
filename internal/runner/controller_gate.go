// The gate_result_v1 stage: contract resolution, ingestion and triage.

package runner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// resultContractLegacy and resultContractGateResultV1 are the REQ-F-006
// `result_contract` values a workflow step can select.
const (
	resultContractLegacy       = "legacy"
	resultContractGateResultV1 = "gate_result_v1"
)

func dispatchResultContract(stepInfo *services.NextStatusInfo) string {
	if stepInfo == nil {
		return ""
	}
	return stepInfo.ResultContract
}

// resultContractFor resolves the REQ-F-006 `result_contract` for the
// dispatched step from stepInfo — the NextStatusInfo the workflow layer
// resolved for the entity's pre-dispatch status (services.EntityService
// populates ResultContract from the step's `result_contract` YAML field,
// defaulting to "legacy" on omission — T-E34-F05-005). Unknown contract
// values return an error.
func resultContractFor(stepInfo *services.NextStatusInfo) (string, error) {
	contract := resultContractLegacy
	if stepInfo != nil && stepInfo.ResultContract != "" {
		contract = stepInfo.ResultContract
	}
	switch contract {
	case resultContractLegacy, resultContractGateResultV1:
		return contract, nil
	default:
		return "", fmt.Errorf("unknown result_contract %q", contract)
	}
}

// gateStageRunID scopes gaterun's create-once persistence identity
// (gaterun.RunDir/CreateResult, and the durable "run_id" note-metadata tag
// used for reconciliation) to ONE dispatched gate_result_v1 stage, rather
// than reusing runID (opts.RunID) — the single correlation identifier
// generated once at the top of a `shark run` invocation and threaded
// unchanged through every stage's observability events — as the persistence
// identity too.
//
// code-review round-7 Finding 1: gaterun.CreateResult's create-once contract
// treats a run_id as identifying exactly ONE persist operation and returns a
// *gaterun.ConflictError when a second, differently-digested envelope is
// written under the same run_id. Run()'s `for c.runStage(ctx, loop)`
// loop in controller_run.go keeps opts.RunID
// constant across every iteration of one invocation, so a workflow with two
// or more consecutive gate_result_v1 steps for the same entity in one
// invocation (e.g. code_review -> qa) reused opts.RunID for both stages and
// the second stage's envelope collided with the first stage's
// already-accepted result.json.
//
// stageN (the 1-based dispatch iteration counter, already passed to this
// function for transcript naming) is a stable, monotonically-increasing
// per-stage discriminator: every retry of ingestGateResultForDispatch WITHIN
// one dispatched stage (its own initial ingest call plus a possible
// follow-up retirement-confirm call, both inside this one function
// invocation) computes the identical gateStageRunID, so gaterun's own
// replay/idempotent-resume semantics for a SINGLE stage are unaffected. A
// later, different stage is a different iteration and therefore gets its
// own run directory, unable to collide with an earlier stage's accepted
// result. Stage events and transcripts retain opts.RunID as the run-wide
// correlation identifier, so one `shark run` remains greppable in shark.log.
//
// entityKey is included as a discriminator too (code-review round-10
// Finding: cascade-sibling collision). runCascadeChildren dispatches each child
// entity through its own Run()-call-local invocation, copying stage.opts into
// childOpts. This leaves opts.RunID unchanged
// across children AND independently restarts stageN at 1 for each child's
// own dispatch loop. Two cascade siblings — different entities, dispatched
// as children of the SAME parent cascade — whose first dispatched step is
// both gate_result_v1 therefore computed the identical
// "<runID>-g1" string before this fix: same run directory, and the second
// sibling's differently-digested envelope collided with the first's
// already-accepted result.json (a *gaterun.ConflictError), aborting the
// whole cascade. Folding entityKey into the identity gives every entity its
// own subtree under the shared runID regardless of dispatch order/timing,
// while stageN keeps distinguishing sequential stages for that SAME entity
// (the property this function originally protected — see the Finding-1
// comment above). Entity keys are validated at the model layer against
// hyphen/digit/letter-only patterns (internal/models/validation.go), so the
// interpolated key can never introduce a character gaterun.ValidateRunID's
// allowlist (alphanumeric, "-", "_", ".") would reject.
//
// --resume-run does not need to know this format: it takes an opaque run_id
// string (whatever value this function produced, recorded durably in
// gatepersist's own "run_id" note-metadata tag — see
// gatepersist/operations.go's metaRunID) and looks it up via
// gaterun.RunDir(projectRoot, runID) unchanged, so a formula change here
// requires no change on the resume side.
func gateStageRunID(runID, entityKey string, stageN int) string {
	return fmt.Sprintf("%s-%s-g%d", runID, entityKey, stageN)
}

// ingestGateResultForDispatch is handleSpawnAgent's gate_result_v1
// continuation: it treats the dispatch reply as a candidate worker-control
// envelope (the ENTIRE trimmed reply must be the envelope JSON object,
// matching recommendedOutcome's own "whole trimmed value only" safety
// property) and delegates to the shared IngestGateResult boundary
// (gate_ingest.go) that Rider's `--apply-result` CLI surface also calls.
//
// RetirementConfirmed is resolved in two phases rather than passed as true
// unconditionally (T-E34-F05-004 rework, UAT CRITICAL finding #2): the
// Run() main loop (the `for c.runStage(ctx, loop)` loop in
// controller_run.go) keeps dispatching further stages for the SAME
// entity and claim/lease session while this invocation has another stage.
// The invocation ends on a terminal target or stalled bug, as stopsRun
// decides, and when the repeat guard halts: an applied rework route that
// repeats without progress, or whose progress cannot be identified (B092).
// Confirming retirement (which releases the lease via
// gatepersist.Coordinator's Lease.Release)
// unconditionally on the first gate stage would free the lease while later
// stages are still about to dispatch agents against the same entity,
// exactly the cross-stage lease-lifetime bug the UAT report identified.
// So: ingest once with RetirementConfirmed: false to learn the resolved
// target status, then — only if `stopsRun` or the repeat guard says the
// invocation will stop — ingest again with
// RetirementConfirmed: true to finalize retirement. The second call is safe
// and non-duplicating: per
// gatepersist.Coordinator.Persist's PersistenceStateTransitioned branch, it
// only re-verifies the already-applied transition and (idempotently) closes
// out retirement — it does not repeat any note write or the transition
// itself (the same pattern run_resume.go's resumeGateIngestIfConfigured
// already documents and relies on).
func (c *RunController) ingestGateResultForDispatch(
	ctx context.Context, key, currentStatus string,
	nextInfo *services.NextStatusInfo, action *config.PopulatedAction, opts RunOptions,
	dispatchResult *DispatchResult, transcriptDisabled *bool, stageN int, triageNotesBefore int,
) (string, *gaterun.StatusProjection, error) {
	ingestResult, err := c.ingestGateStage(ctx, key, currentStatus, nextInfo, action, opts, dispatchResult, transcriptDisabled, stageN, triageNotesBefore)
	if err != nil {
		return "", nil, err
	}
	return ingestResult.ToStatus, ingestResult.Status, nil
}

// ingestGateStage is ingestGateResultForDispatch returning the full ingestion
// result, so the caller can classify the admitted outcome role.
func (c *RunController) ingestGateStage(
	ctx context.Context, key, currentStatus string,
	nextInfo *services.NextStatusInfo, action *config.PopulatedAction, opts RunOptions,
	dispatchResult *DispatchResult, transcriptDisabled *bool, stageN int, triageNotesBefore int,
) (*GateIngestResult, error) {
	if c.gateIngest == nil || c.gateIngest.Coordinator == nil {
		return nil, fmt.Errorf("gate_result_v1 step %s requires a configured GateResult persistence coordinator", key)
	}

	baseReq := c.gateRequest(key, currentStatus, nextInfo, opts, dispatchResult, stageN)
	observed, injected, err := c.observeBugTriage(ctx, opts, key, currentStatus, baseReq, triageNotesBefore, dispatchResult.Started)
	if err != nil {
		return nil, fmt.Errorf("parent triage observation: %w", err)
	}
	baseReq.EnvelopeBytes, baseReq.ParentObservationInjected = observed, injected

	halts := c.gateReworkObserver(ctx, stageRun{key: key, status: currentStatus, opts: opts}, action, baseReq)
	ingestResult, err := c.ingestAndRetire(ctx, baseReq, ResearchSelection{Binding: opts.ResearchCheckout}, halts)
	if err != nil {
		return nil, err
	}

	stage := spawnStage{
		stageRun: stageRun{key: key, status: currentStatus, opts: opts},
		action:   action, stageN: stageN, transcriptDisabled: transcriptDisabled,
	}
	c.completeDispatchStage(ctx, stage, dispatchResult, ingestResult.ToStatus)
	emitStageTransition(ctx, opts.Observability, stageTransitionParams{
		EntityKey:  key,
		FromStatus: currentStatus,
		ToStatus:   ingestResult.ToStatus,
		RunID:      opts.RunID,
	})
	return ingestResult, nil
}

// gateRequest builds the ingestion request for one dispatched gate stage.
func (c *RunController) gateRequest(key, currentStatus string, nextInfo *services.NextStatusInfo, opts RunOptions, dispatchResult *DispatchResult, stageN int) GateIngestRequest {
	// T-E34-F05-005: the workflow layer now resolves outcome_roles per step
	// (nextInfo.OutcomeRoles, from the step's own `outcome_roles` YAML map).
	// c.gateIngest.OutcomeRoles is kept only as a fallback for callers that
	// still inject a flat run-wide override (e.g. existing tests) when the
	// resolved step map is empty.
	outcomeRoles := nextInfo.OutcomeRoles
	if len(outcomeRoles) == 0 {
		outcomeRoles = c.gateIngest.OutcomeRoles
	}

	return GateIngestRequest{
		EnvelopeBytes: []byte(strings.TrimSpace(dispatchResult.Reply())),
		Coordinator:   c.gateIngest.Coordinator,
		ProjectRoot:   opts.ProjectRoot,
		WorkingDir:    opts.WorkingDir,
		RunID:         gateStageRunID(opts.RunID, key, stageN),
		EntityKey:     key,
		EntityType:    models.EntityType(opts.EntityType),
		SourceStatus:  currentStatus,
		Gate:          currentStatus,
		Session:       gatepersist.Session{ID: opts.SessionID},
		OutcomeRoles:  outcomeRoles,
		Outcomes:      nextInfo.Outcomes,
	}
}

// gateReworkObserver observes an applied route_rework result and reports
// whether the run has to stop on it.
func (c *RunController) gateReworkObserver(ctx context.Context, stage stageRun, action *config.PopulatedAction, req GateIngestRequest) func(*GateIngestResult) bool {
	return func(result *GateIngestResult) bool {
		if result.Role != gateresult.RoleRouteRework && result.Role != gateresult.RoleKickbackRework {
			return false
		}
		route := reworkRoute{
			stage: stage, action: action.Action, outcome: result.OutcomeKey, role: string(result.Role),
			configured: req.Outcomes[result.OutcomeKey], applied: result.ToStatus, gate: true,
		}
		route.evidence = func() (string, error) { return gateEvidenceDigest(req.EnvelopeBytes, route) }
		halted := c.observeRework(ctx, route)
		guard := stage.opts.rework
		if c.gateIngest.ReworkHistory == nil || guard == nil || guard.pause != "" {
			return halted
		}
		c.gateWindowDecision(ctx, guard, req)
		return halted || guard.repeated || guard.pause != "" || guard.failure != nil
	}
}

// ingestAndRetire ingests the envelope and confirms retirement when this
// invocation will stop on the resolved target.
func (c *RunController) ingestAndRetire(ctx context.Context, baseReq GateIngestRequest, sel ResearchSelection, halts func(*GateIngestResult) bool) (*GateIngestResult, error) {
	req := baseReq
	req.RetirementConfirmed = false
	ingestResult, err := IngestSelectedGateResult(ctx, req, sel)
	if err != nil {
		return nil, err
	}

	// Confirm retirement when this invocation will stop: a terminal target, a
	// same-stage result that cannot make progress without another invocation,
	// or a rework route that repeated without progress.
	if !c.stopsRun(string(baseReq.EntityType), baseReq.SourceStatus, ingestResult.ToStatus, isHoldRole(ingestResult.Role)) && !halts(ingestResult) {
		return ingestResult, nil
	}
	retireReq := baseReq
	retireReq.RetirementConfirmed = true
	// RunConcluded: true — this IS the Run() loop's last dispatch for
	// this entity/session: runStage stops on the resolved terminal, stalled or
	// repeated outcome. Both signals gatepersist.Coordinator requires for release are
	// true here.
	retireReq.RunConcluded = true
	return IngestSelectedGateResult(ctx, retireReq, sel)
}

// isHoldRole reports whether an admitted outcome role holds the entity.
func isHoldRole(role gateresult.OutcomeRole) bool {
	return role == gateresult.RoleBlocked || role == gateresult.RoleHold
}

// sameStatus reports whether two statuses are the same step of an entity level.
func (c *RunController) sameStatus(entityType, a, b string) bool {
	level := c.workflowSvc.ForLevel(entityType)
	return strings.EqualFold(level.NormalizeStatus(a), level.NormalizeStatus(b))
}

// stopsRun reports whether the run loop stops after moving from one status to
// another. A hold that lands on the dispatched step stops the run, since
// dispatching the same step again cannot change the verdict. A bug stops on any
// same-status result.
func (c *RunController) stopsRun(entityType, fromStatus, toStatus string, hold bool) bool {
	if c.workflowSvc.ForLevel(entityType).IsTerminalStatus(toStatus) {
		return true
	}
	if !hold && entityType != "bug" {
		return false
	}
	return c.sameStatus(entityType, fromStatus, toStatus)
}

// bugReviewGate reports whether the dispatch is a bug code-review gate that
// reads parent-measured triage observations.
func (c *RunController) bugReviewGate(opts RunOptions, currentStatus string) bool {
	if opts.EntityType != "bug" || c.gateIngest == nil || c.gateIngest.Coordinator == nil {
		return false
	}
	return strings.EqualFold(c.workflowSvc.ForLevel("bug").NormalizeStatus(currentStatus), "code_review")
}

// countTriageNotes snapshots the entity's tracker notes before dispatch. A
// negative result means no parent measurement is available.
func (c *RunController) countTriageNotes(ctx context.Context, opts RunOptions, key, currentStatus string) int {
	if !c.bugReviewGate(opts, currentStatus) {
		return -1
	}
	count, err := countBugEntityNotes(ctx, c.gateIngest.Coordinator.NoteReader, models.EntityType(opts.EntityType), key)
	if err != nil {
		return -1
	}
	return count
}

// observeBugTriage lets the controller, as the parent, measure the host actions
// of a bug code review and inject the resulting observation. It never accepts a
// file the worker could have planted.
func (c *RunController) observeBugTriage(ctx context.Context, opts RunOptions, key, currentStatus string, req GateIngestRequest, before int, started time.Time) ([]byte, bool, error) {
	if before < 0 || !c.bugReviewGate(opts, currentStatus) {
		return req.EnvelopeBytes, false, nil
	}
	after, err := countBugEntityNotes(ctx, c.gateIngest.Coordinator.NoteReader, models.EntityType(opts.EntityType), key)
	if err != nil {
		return req.EnvelopeBytes, false, nil
	}
	writes := after - before
	if writes < 0 {
		writes = -writes
	}
	workingDir := req.WorkingDir
	if workingDir == "" {
		workingDir = req.ProjectRoot
	}
	return ObserveBugReportOnlyTriage(ctx, BugTriageWindow{ProjectRoot: req.ProjectRoot, WorkingDir: workingDir, RunID: req.RunID, TrackerWrites: writes, Started: started, RequireLedger: true}, req.EnvelopeBytes)
}
