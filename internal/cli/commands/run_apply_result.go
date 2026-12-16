// This file implements `shark run <entity-key> --apply-result=<result-file>
// --run-id=<run_id> --session=<authorized-session-id>` (T-E34-F05-004,
// REQ-F-005): Rider's initial-ingestion CLI surface. It reads a candidate
// worker-control envelope from result-file and calls the exact same shared
// boundary (runner.IngestGateResult) the core runner calls directly from
// internal/runner/controller.go's gate_result_v1 branch — Rider is not a
// second implementation, it is a second caller of one function. Do not add
// a Rider-only parser or persistence sequence here.
package commands

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

var (
	runApplyResultPath             string
	runApplyRunID                  string
	runParentTriageObservationPath string
	runTrackerLedgerEnv            bool
)

func init() {
	runCmd.Flags().StringVar(&runApplyResultPath, "apply-result", "", "Path to a worker-control envelope file to ingest for this entity (T-E34-F05-004); requires --run-id and --session")
	runCmd.Flags().BoolVar(&runTrackerLedgerEnv, "tracker-ledger-env", false, "Create the run's tracker attempt ledger and print the environment assignments the host must give the review worker; requires --run-id")
	runCmd.Flags().StringVar(&runApplyRunID, "run-id", "", "Durable run_id for --apply-result")
	runCmd.Flags().StringVar(&runParentTriageObservationPath, "parent-triage-observation", "", "Parent-created triage observation sidecar under this run's .shark/runs directory; never worker evidence")
}

// resolveApplyResultWorkflowService is the production wiring runApplyResult
// uses to build applyResultDeps.WorkflowSvc: cli.GetWorkflowService() scoped
// via .ForLevel(entityType) to this entity's own workflow level
// (code-review round-8 finding: an unscoped cli.GetWorkflowService() defaults
// to task-level statuses/terminal set, which are wrong for e.g. tech_debt's
// resolved/wont_fix outcomes — task-level workflow has no "resolved" status
// at all, so an unscoped IsTerminalStatus("resolved") silently returns
// false).
//
// Extracted to its own one-line function, rather than left inlined at the
// applyResultDeps construction site (code-review round-9 Finding 2), so a
// test can call this exact statement directly and assert its .ForLevel
// scoping without pulling in runApplyResult's other real-DB-backed
// dependencies (verifyClaimSession, buildTransitioner, buildGateCoordinator)
// that the CLI-tests golden rule (never a real database in a CLI-command
// test; see .claude/rules/testing/cli-tests.md) forbids exercising directly
// in this package's tests. cli.GetWorkflowService() itself never touches the
// database — it only reads .sharkconfig.json/workflow YAML (falling back to
// the embedded default bundle) — so calling it from a test is within the
// golden rule's bounds; see aliases_test.go/feature_helpers_test.go/
// status_priority_test.go for existing precedent of CLI-command tests
// calling cli.GetWorkflowService() directly.
func resolveApplyResultWorkflowService(entityType string) terminalStatusChecker {
	return cli.GetWorkflowService().ForLevel(entityType)
}

// applyResultOutcomeRolesOverride lets tests inject a resolved outcome_roles
// map without a real workflow config source. Production callers leave this
// nil so applyResultIngest falls back to nextInfo.OutcomeRoles — the
// workflow-resolved map from the step's `outcome_roles` YAML field
// (T-E34-F05-005) — instead of guessing a role.
var applyResultOutcomeRolesOverride map[string]gateresult.OutcomeRole

// runApplyResultSet reports whether --apply-result was provided, so runRun
// can branch before any claim/dispatch state is touched (mirroring
// --resume-run's short-circuit).
func runApplyResultSet() bool {
	return runApplyResultPath != ""
}

// readBoundedEnvelopeFile reads path bounded at
// workercontrol.MaxEnvelopeBytes+1 bytes (UAT round-2 Finding 2): the prior
// unconditional os.ReadFile buffered the ENTIRE file into memory before
// workercontrol.Decode ever evaluated MaxEnvelopeBytes, so a maliciously
// huge --apply-result file was still fully read into memory first, defeating
// the point of that bound.
//
// It delegates to gaterun.ReadBoundedRegularFile (code-review round-6
// finding), which gives this CLI-flag-supplied path the exact same
// no-follow-open + fstat-regular-file-check safety internal/gaterun's own
// readRegularBounded uses for the sidecar transport's file reads (fsio.go).
// The prior plain os.Open here silently followed a symlink target, and would
// hang indefinitely if pointed at a FIFO with no writer connected — the size
// bound via io.LimitReader doesn't help there, since it still blocks reading
// from an open FIFO below the limit. See fsio_path.go's doc comment for why
// this is a shared entry point rather than a duplicated implementation.
func readBoundedEnvelopeFile(path string) ([]byte, error) {
	data, err := gaterun.ReadBoundedRegularFile(path, workercontrol.MaxEnvelopeBytes)
	if err != nil {
		if errors.Is(err, gaterun.ErrSizeLimitExceeded) {
			return nil, fmt.Errorf("exceeds the maximum envelope size of %d bytes", workercontrol.MaxEnvelopeBytes)
		}
		return nil, err
	}
	return data, nil
}

// runTrackerLedgerSetup creates the run's ledger and prints the environment the
// host exports before dispatching the review worker, so the worker's shark
// invocations are recorded for BindTrackerLedger to read at apply-result.
func runTrackerLedgerSetup() error {
	if runApplyRunID == "" {
		return fmt.Errorf("--tracker-ledger-env requires --run-id=<run_id>")
	}
	projectRoot, err := cli.FindProjectRoot()
	if err != nil {
		return fmt.Errorf("resolve project root for --tracker-ledger-env: %w", err)
	}
	env, err := runner.PrepareTrackerAttemptEnv(projectRoot, runApplyRunID)
	if err != nil {
		return err
	}
	for _, assignment := range env {
		fmt.Println(assignment)
	}
	return nil
}

func runApplyResult(cmd *cobra.Command, entityType, entityKey string) error {
	if runApplyRunID == "" {
		return fmt.Errorf("--apply-result requires --run-id=<run_id>")
	}
	if runSession == "" {
		return fmt.Errorf("--apply-result requires --session=<authorized-session-id>")
	}

	// REQ-F-002 authorization gate (UAT CRITICAL finding #1): --session must
	// name the ACTIVE claim/lease session on this entity, not merely be a
	// non-empty string. Verified before any file read or coordinator
	// construction so a mismatched/nonexistent/expired session produces zero
	// writes.
	if err := verifyClaimSession(cmd.Context(), entityType, entityKey, runSession); err != nil {
		return fmt.Errorf("apply-result authorization failed: %w", err)
	}

	envelopeBytes, err := readBoundedEnvelopeFile(runApplyResultPath)
	if err != nil {
		return fmt.Errorf("read --apply-result file %q: %w", runApplyResultPath, err)
	}

	projectRoot, err := cli.FindProjectRoot()
	if err != nil {
		return fmt.Errorf("resolve project root for --apply-result: %w", err)
	}

	result, err := applyResultFromCLI(cmd.Context(), entityType, entityKey, projectRoot, envelopeBytes)
	if err != nil {
		return err
	}
	stop, err := reworkStops.Evaluate(cmd.Context(), models.EntityType(entityType), entityKey)
	if err != nil {
		return fmt.Errorf("result applied, but the rework stop decision is unavailable: %w", err)
	}
	if err := reapCreatedCheckout(cmd.Context(), runner.NewGitWorktreeCreator(), projectRoot, runApplyRunID); err != nil {
		// Discard the write error because the applied result already took effect.
		_, _ = fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}

	return cli.OutputJSON(applyResultOutput{
		RunID:        runApplyRunID,
		EntityKey:    entityKey,
		EntityType:   entityType,
		OutcomeKey:   result.OutcomeKey,
		Role:         string(result.Role),
		ToStatus:     result.ToStatus,
		Transitioned: result.Transitioned,
		Status:       result.Status,
		ReworkStop:   &stop,
	})
}

// applyResultFromCLI builds the real dependencies and ingests the result.
func applyResultFromCLI(ctx context.Context, entityType, entityKey, projectRoot string, envelopeBytes []byte) (*runner.GateIngestResult, error) {
	transitioner, err := buildTransitioner(ctx, entityType)
	if err != nil {
		return nil, fmt.Errorf("failed to build transitioner for %s: %w", entityType, err)
	}

	coordinator, err := buildGateCoordinator(ctx)
	if err != nil {
		return nil, fmt.Errorf("build GateResult persistence coordinator: %w", err)
	}

	result, err := applyResultIngest(ctx, applyResultDeps{
		Transitioner:          transitioner,
		Coordinator:           coordinator,
		ProjectRoot:           projectRoot,
		WorkingDir:            runWorkDir,
		RunID:                 runApplyRunID,
		EntityType:            entityType,
		EntityKey:             entityKey,
		SessionID:             runSession,
		ParentObservationPath: runParentTriageObservationPath,
		OutcomeRoles:          applyResultOutcomeRolesOverride,
		WorkflowSvc:           resolveApplyResultWorkflowService(entityType),
	}, envelopeBytes)
	if err != nil {
		return nil, fmt.Errorf("apply-result ingestion failed: %w", err)
	}
	return result, nil
}

// applyResultDeps bundles applyResultIngest's dependencies so tests can
// inject a mocked runner.EntityTransitioner and gatepersist.Coordinator
// (per the CLI-tests golden rule: never a real database in a CLI-command
// test). runApplyResult builds real ones from cli's global service
// accessors and buildTransitioner.
type applyResultDeps struct {
	Transitioner          runner.EntityTransitioner
	Coordinator           *gatepersist.Coordinator
	ProjectRoot           string
	WorkingDir            string
	RunID                 string
	EntityType            string
	EntityKey             string
	SessionID             string
	ParentObservationPath string
	OutcomeRoles          map[string]gateresult.OutcomeRole

	// WorkflowSvc resolves whether the ingested gate result's target status
	// is terminal, mirroring internal/runner/controller.go's
	// ingestGateResultForDispatch resolve-terminal-then-re-ingest-with-both-
	// flags pattern (code-review round-7 Finding 2). Required: applyResultIngest
	// fails loud rather than silently never confirming retirement when nil.
	WorkflowSvc terminalStatusChecker
}

// terminalStatusChecker is the narrow interface applyResultIngest needs to
// decide whether an ingested gate result's resolved target status is
// terminal. Defined at point of use per project convention
// (.claude/rules/go/patterns.md); *workflow.Service satisfies it.
type terminalStatusChecker interface {
	IsTerminalStatus(status string) bool
}

// attachApplyObservation binds the run's tracker ledger and attaches the
// host-written parent triage observation, when one was supplied.
func attachApplyObservation(deps applyResultDeps, envelopeBytes []byte) ([]byte, error) {
	if deps.ParentObservationPath == "" {
		return envelopeBytes, nil
	}
	// The host-written observation is completed from the run's ledger, so a
	// withdrawal on this route is admitted against the same record as the
	// controller's. A run without a ledger fails here, closed.
	if err := runner.BindTrackerLedger(deps.ProjectRoot, deps.WorkingDir, deps.RunID, deps.ParentObservationPath, envelopeBytes); err != nil {
		return nil, fmt.Errorf("bind tracker attempt ledger: %w", err)
	}
	attached, err := runner.AttachParentTriageObservation(deps.ProjectRoot, deps.RunID, deps.ParentObservationPath, envelopeBytes)
	if err != nil {
		return nil, fmt.Errorf("attach parent triage observation: %w", err)
	}
	return attached, nil
}

// applyResultResearchGated reports whether the entity's step can consume a
// research report, so a supplied --workdir must then be bound to a checkout.
func applyResultResearchGated(checker terminalStatusChecker, status string) bool {
	svc, ok := checker.(*workflow.Service)
	return ok && services.CanReadResearchAt(svc, status)
}

// applyResultIngest is the pure, directly-testable core of --apply-result:
// read the entity's current status/outcomes, then call the same
// runner.IngestGateResult boundary the core runner calls. It is also what a
// parity test compares against a direct runner.IngestGateResult call for
// the same fixture (T-E34-F05-004's REQ-F-005 acceptance criterion).
func applyResultIngest(ctx context.Context, deps applyResultDeps, envelopeBytes []byte) (*runner.GateIngestResult, error) {
	if deps.WorkflowSvc == nil {
		return nil, fmt.Errorf("apply-result ingestion: WorkflowSvc dependency is required to resolve terminal status")
	}
	workingDir := deps.WorkingDir
	nextInfo, gate, err := resolveApplyGate(ctx, deps, &workingDir)
	if err != nil {
		return nil, err
	}

	// T-E34-F05-005: prefer the workflow-resolved outcome_roles map
	// (nextInfo.OutcomeRoles) so Rider's --apply-result path and the core
	// runner's gate_result_v1 branch enforce the exact same per-step role
	// map. deps.OutcomeRoles remains available for tests/operators that need
	// to override the resolved map explicitly.
	outcomeRoles := deps.OutcomeRoles
	if len(outcomeRoles) == 0 {
		outcomeRoles = nextInfo.OutcomeRoles
	}

	baseReq := runner.GateIngestRequest{
		EnvelopeBytes:             envelopeBytes,
		Coordinator:               deps.Coordinator,
		ProjectRoot:               deps.ProjectRoot,
		WorkingDir:                workingDir,
		RunID:                     deps.RunID,
		EntityKey:                 deps.EntityKey,
		EntityType:                models.EntityType(deps.EntityType),
		SourceStatus:              nextInfo.CurrentStatus,
		Gate:                      gate,
		Session:                   gatepersist.Session{ID: deps.SessionID},
		OutcomeRoles:              outcomeRoles,
		Outcomes:                  nextInfo.Outcomes,
		ParentObservationInjected: deps.ParentObservationPath != "",
	}

	sel := runner.ResearchSelection{Gated: applyResultResearchGated(deps.WorkflowSvc, nextInfo.CurrentStatus)}
	req := baseReq
	req.RetirementConfirmed = false
	preparedEnvelope := envelopeBytes
	result, err := runner.IngestSelectedGateResultWithPreparation(ctx, req, sel, func() ([]byte, error) {
		prepared, prepareErr := attachApplyObservation(deps, envelopeBytes)
		if prepareErr == nil {
			preparedEnvelope = prepared
		}
		return prepared, prepareErr
	})
	if err != nil {
		return nil, err
	}
	baseReq.EnvelopeBytes = preparedEnvelope

	return retireIfTerminal(ctx, deps, baseReq, sel, result)
}

func useCompletedApplyIdentity(deps applyResultDeps, next *services.NextStatusInfo, workingDir *string) (string, error) {
	dir, err := gaterun.RunDir(deps.ProjectRoot, deps.RunID)
	if err != nil {
		return "", err
	}
	state, found, err := gaterun.LoadOperationState(dir)
	if err != nil || !found || state.PersistenceState != gaterun.PersistenceStateTransitioned {
		return next.CurrentStatus, err
	}
	resolver, ok := deps.WorkflowSvc.(gateStepResolver)
	if !ok {
		return "", fmt.Errorf("apply-result: cannot resolve stored gate %s", state.Gate)
	}
	if deps.EntityType != "bug" && *workingDir != "" {
		if err := verifyCompletedApplySelection(dir, deps.ProjectRoot, *workingDir); err != nil {
			return "", err
		}
	}
	next.CurrentStatus = state.SourceStatus
	next.Outcomes = resolver.GetOutcomes(state.Gate)
	next.OutcomeRoles = resolver.GetOutcomeRoles(state.Gate)
	if deps.EntityType != "bug" {
		*workingDir = "" // Completed replay verifies stored identity, not checkout availability.
	}
	return state.Gate, nil
}

// retireIfTerminal re-ingests with retirement confirmed once the target is terminal.
func retireIfTerminal(ctx context.Context, deps applyResultDeps, baseReq runner.GateIngestRequest, sel runner.ResearchSelection, result *runner.GateIngestResult) (*runner.GateIngestResult, error) {
	// code-review round-7 Finding 2: --apply-result previously left
	// RetirementConfirmed/RunConcluded at their zero value (false)
	// unconditionally, unlike internal/runner/controller.go's
	// ingestGateResultForDispatch, so the claim/lease was never released on
	// this path — even on a terminal outcome — until TTL expiry. Mirror that
	// method's resolve-terminal-then-re-ingest-with-both-flags pattern:
	// --apply-result is a standalone, single-shot invocation for exactly one
	// gate stage (unlike the core runner's multi-stage Run() loop), so
	// RunConcluded is unconditionally true alongside RetirementConfirmed
	// once the resolved target status is terminal. The second call is safe
	// and non-duplicating — see ingestGateResultForDispatch's doc comment.
	if deps.WorkflowSvc.IsTerminalStatus(result.ToStatus) {
		retireReq := baseReq
		retireReq.RetirementConfirmed = true
		retireReq.RunConcluded = true
		if retireReq.EntityType != models.EntityTypeBug {
			// The first application persisted the selected registration.
			retireReq.WorkingDir = ""
			sel = runner.ResearchSelection{}
		}
		retireResult, retireErr := runner.IngestSelectedGateResult(ctx, retireReq, sel)
		if retireErr != nil {
			return nil, retireErr
		}
		result = retireResult
	}

	return result, nil
}

type applyResultOutput struct {
	RunID        string `json:"run_id"`
	EntityKey    string `json:"entity_key"`
	EntityType   string `json:"entity_type"`
	OutcomeKey   string `json:"outcome_key"`
	Role         string `json:"role"`
	ToStatus     string `json:"to_status"`
	Transitioned bool   `json:"transitioned"`

	// Status is the T-E34-F05-004 REQ-F-005 operator status projection
	// (worker phase, nested operation, elapsed time, retirement state,
	// result location), the same shape --resume-run reports.
	Status *gaterun.StatusProjection `json:"status,omitempty"`

	// ReworkStop is the native decision for this entity after the result
	// applied; Rider stops before its next claim when it pauses.
	ReworkStop *runner.ReworkStop `json:"rework_stop"`
}

// typedGateTransitioner resolves the typed service owning entityType, the same
// one `shark run` transitions through, so gate_result_v1 transitions keep its
// hooks. It returns nil for entity types without one (ideas).
func typedGateTransitioner(entityType models.EntityType) gatepersist.StatusTransitioner {
	svc, err := buildTransitioner(context.Background(), string(entityType))
	if err != nil {
		return nil
	}
	return svc
}

// buildGateCoordinator wires a real gatepersist.Coordinator from the CLI's
// global service accessors, via the same adapters (gatepersist.adapters.go)
// used everywhere else a coordinator is constructed. It is the CLI-side
// mirror of the construction run.go's runRun already uses for reachable
// gate_result_v1 dispatch steps.
func buildGateCoordinator(ctx context.Context) (*gatepersist.Coordinator, error) {
	noteSvc, err := cli.GetNoteService(ctx)
	if err != nil {
		return nil, fmt.Errorf("get note service: %w", err)
	}
	entitySvc := cli.GetEntityService()
	registry := cli.GetEntityRegistry()
	workflowSvc := cli.GetWorkflowService()
	transitioner := gatepersist.NewEntityServiceTransitioner(entitySvc, registry, workflowSvc)
	transitioner.SetTypedTransitioners(typedGateTransitioner)
	validator := gatepersist.NewWorkflowStatusValidator(workflowSvc)
	history := cli.GetEntityHistoryService()
	// getRunClaimService() (not cli.GetClaimService() directly) so tests can
	// inject a mocked claim store via runClaimSvcOverride (the CLI-tests
	// golden rule: never a real database in a CLI-command test) and so this
	// coordinator's re-verification (ClaimVerifier, below) reads from the
	// exact same claim state run.go's initial verifyClaimSession checked.
	claimSvc := getRunClaimService()
	questionBlocker := cli.GetQuestionBlocker()
	transitioner.SetReviewReworkDependencies(cli.GetTaskService(), cli.GetFeatureService(), claimSvc, questionBlocker)

	coordinator := gatepersist.NewCoordinator(noteSvc, noteSvc, history, validator, transitioner, transitioner, claimSvc, transitioner)
	coordinator.ReworkRoutes = validator
	coordinator.QuestionBlocker = questionBlocker
	coordinator.RoutedRework = transitioner
	// UAT round-2 Finding 1: fold a second claim-ownership check into
	// Persist's own critical section (the per-run lock), immediately before
	// its mutating writes — closing the TOCTOU window between run.go's
	// one-time verifyClaimSession call (above, before this coordinator is
	// even built) and Persist's actual writes. See
	// gatepersist.ClaimVerifier's doc comment.
	coordinator.ClaimVerifier = claimSvc
	admit := runner.NewBugGateAdmissionForWorkflow(noteSvc, history, workflowSvc.ForLevel("bug"), func(ctx context.Context, key string) (models.Entity, error) {
		repo, err := registry.GetRepository(models.EntityType(DetectEntityType(key)))
		if err != nil {
			return nil, err
		}
		return repo.GetByKey(ctx, NormalizeKey(key))
	})
	coordinator.Admission = func(ctx context.Context, req gatepersist.Request) error {
		if err := admit(ctx, req); err != nil {
			return err
		}
		if req.EntityType != models.EntityTypeBug || req.Gate != "plan_review" || req.Role != gateresult.RoleSuccess {
			return nil
		}
		return runner.ValidateBugPlanReviewReport(ctx, req, cli.GetBugService())
	}
	coordinator.BeforeTransition = func(ctx context.Context, req gatepersist.Request) error {
		if req.EntityType != models.EntityTypeBug || req.Gate != "plan_review" || req.Role != gateresult.RoleSuccess {
			return nil
		}
		return runner.PrepareBugPlanApproval(ctx, req, cli.GetBugService())
	}
	coordinator.BeforeTransition = withBugReviewCoverage(coordinator.BeforeTransition, noteSvc, history, workflowSvc.ForLevel("bug"))
	return coordinator, nil
}
