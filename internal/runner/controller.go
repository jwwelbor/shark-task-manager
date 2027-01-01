// Package runner provides the AgentDispatcher interface and related types for
// invoking external AI agents (Claude, Codex, etc.) as part of the E22 run loop.
// This file defines the RunController, its interfaces, and supporting data types.
package runner

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// GateIngestDeps carries T-E34-F05-004's shared GateResult ingestion
// coordinator and outcome-role resolution for gate_result_v1 steps. Optional
// on RunControllerDeps: nil is safe as long as no configured step's
// result_contract resolves to gate_result_v1 — dispatch reaches this branch
// only for a step whose `result_contract: gate_result_v1` YAML resolves
// through resultContractFor (T-E34-F05-005).
type GateIngestDeps struct {
	// Coordinator persists a validated GateResult and applies the guarded
	// main-entity transition (T-E34-F05-003).
	Coordinator *gatepersist.Coordinator
	// ReworkHistory reads persisted GateResult sidecars for cross-run progress.
	ReworkHistory GateReworkWindowReader
	// OutcomeRoles is a fallback flat, run-wide outcome-role map used only
	// when a dispatched step's own resolved NextStatusInfo.OutcomeRoles is
	// empty (e.g. tests wiring a coordinator without a real workflow config
	// source). Real dispatch resolves outcome_roles per step from the
	// workflow's `outcome_roles` YAML map (T-E34-F05-005); see
	// ingestGateResultForDispatch.
	OutcomeRoles map[string]gateresult.OutcomeRole
}

// RunOptions controls run loop behavior.
type RunOptions struct {
	// DryRun, when true, prints actions but does not dispatch agents or advance status.
	DryRun bool

	// Verbose, when true, prints detailed stage progress to stderr.
	Verbose bool

	// Progress, when set, is called for high-signal run loop checkpoints.
	// Callers can use this for user-facing progress output without coupling
	// to internal logger internals.
	Progress func(RunProgress)

	// WorkingDir is an optional working directory override for agent processes.
	WorkingDir string

	// ResearchRoot is the canonicalized project root of the selected checkout
	// whose research report gates non-bug transitions.
	ResearchRoot string
	// rework is the repeat history of this Run call; each Run sets its own.
	rework *reworkGuard

	// RunID is a correlation identifier generated once at the top of runRun.
	// It is threaded through all stage events so a single run can be grepped
	// from shark.log.
	RunID string

	// SessionID is the lease session acquired for this run. Guarded status
	// advances use it to bind a worker result to this particular run.
	SessionID string

	// Observability carries the observability configuration for this run. The
	// controller uses it to decide whether to emit per-stage slog events and
	// how aggressively to truncate large payloads (stderr/stdout) in error
	// events. When Enabled is false, no run.stage.* events are emitted.
	Observability config.ObservabilityConfig

	// ProjectRoot is the absolute path to the project root. It is used as the
	// base directory for transcript file capture ({project_root}/.shark/runs/...)
	// when observability.capture_agent_transcripts == true. When empty, the
	// controller skips transcript writing even if transcripts are enabled.
	ProjectRoot string

	// EntityType identifies the current entity type being run.
	// It is required for cascade child service lookups when the current action
	// is "cascade".
	EntityType string

	// HarnessOverride carries the explicit --harness/--harness-version/
	// --harness-model flag values read once by the CLI command (spec.md
	// §3.3 AC-T2). It is the top precedence tier for every entity the
	// controller visits during this run, including cascade children copied by
	// runCascadeChildren.
	HarnessOverride services.HarnessIdentity

	// RouteOverride carries an explicit --route <class|route> override.
	// Consumed by the first worker dispatch stage only and never forwarded
	// to later stages or cascade children (REQ-F-009).
	RouteOverride string

	// AllowSameModel carries an explicit --allow-same-model "<reason>" override
	// for strict independence checks (REQ-F-026). Consumed with RouteOverride
	// on the first worker dispatch stage only and never forwarded to later
	// stages or cascade children.
	AllowSameModel    string
	AllowSameModelSet bool

	// MaxDispatches limits the total number of worker dispatches across a Run
	// invocation, including nested cascade children (0 = unlimited).
	MaxDispatches int

	// dispatchBudget shares the invocation-wide worker dispatch budget across
	// parent and nested cascade child controllers.
	dispatchBudget *dispatchBudget
}

// dispatchBudget tracks worker dispatches across one invocation so --once
// (MaxDispatches: 1) stops after a single worker dispatch without blocking
// leading advance_status steps or trailing cascade auto-advance.
type dispatchBudget struct {
	limit int
	used  int
}

func newDispatchBudget(limit int) *dispatchBudget {
	if limit <= 0 {
		return nil
	}
	return &dispatchBudget{limit: limit}
}

func (b *dispatchBudget) exhausted() bool {
	return b != nil && b.limit > 0 && b.used >= b.limit
}

func (b *dispatchBudget) record() {
	if b != nil {
		b.used++
	}
}

func (b *dispatchBudget) usedCount() int {
	if b == nil {
		return 0
	}
	return b.used
}

// RunProgress carries coarse-grained run-loop state for progress callbacks.
// It intentionally contains only stable, human-readable fields and is emitted
// at deterministic checkpoints in the loop.
type RunProgress struct {
	// Iteration is the 1-based run loop counter.
	Iteration int
	// EntityKey is the normalized key being processed.
	EntityKey string
	// Status is the current status for this iteration before the action runs.
	Status string
	// Phase indicates the run checkpoint being reported.
	Phase string
	// Action is the resolved workflow action for this stage (if available).
	Action string
	// AgentType and Provider are action metadata where applicable.
	AgentType string
	Provider  string
	// Route observability fields for stderr progress output (REQ-NF-004).
	Route        string
	ModelClass   string
	RouteSource  string
	Attempt      int
	NextRoute    string
	FailureClass string
}

// RunResult captures the outcome of a run loop execution.
type RunResult struct {
	// EntityKey is the entity that was run.
	EntityKey string `json:"entity_key"`

	// FinalStatus is the entity's status when the loop stopped.
	FinalStatus string `json:"final_status"`

	// StagesCompleted is the number of stages successfully completed.
	StagesCompleted int `json:"stages_completed"`

	// Stages contains per-stage log entries.
	Stages []StageLog `json:"stages"`

	// Outcome is one of: "completed", "paused", "failed", "already_terminal", "no_action".
	Outcome string `json:"outcome"`

	// PauseReason names why automatic rework paused (see PauseReason* consts).
	PauseReason string `json:"pause_reason,omitempty"`

	// ReworkStop is the structured decision behind a rework pause.
	ReworkStop *ReworkStop `json:"rework_stop,omitempty"`

	// TotalDuration is the wall-clock time for the entire run.
	TotalDuration time.Duration `json:"total_duration_ns"`

	// Error is the error message if outcome is "failed" (empty otherwise).
	Error string `json:"error,omitempty"`

	// RefusedReplyPath is the project-relative file holding a worker reply
	// the run could not use.
	RefusedReplyPath string `json:"refused_reply_path,omitempty"`

	// QuestionBlock is the optional compact I-03 handoff when a directly
	// linked open blocking Question pauses this run before dispatch work.
	QuestionBlock *services.QuestionBlock `json:"question_block,omitempty"`

	// Outstanding names an accepted worker result whose research transition
	// did not apply. The result and the selected checkout it reads from are
	// kept so `--resume-run` can finish the transition.
	Outstanding *OutstandingTransition `json:"outstanding_transition,omitempty"`
}

// OutstandingTransition identifies the entity, per-stage run and checkout of
// an accepted result that still has to be applied.
type OutstandingTransition struct {
	EntityKey         string `json:"entity_key"`
	RunID             string `json:"run_id"`
	CheckoutPath      string `json:"checkout_path"`
	RecoveryUncertain bool   `json:"recovery_uncertain,omitempty"`
}

// StageLog captures per-stage execution details.
type StageLog struct {
	// EntityKey is the entity this stage was executed for. Cascade children
	// populate their own key so stages remain attributable after the parent
	// flattens child Stages into its own result.
	EntityKey string `json:"entity_key"`

	// Status is the workflow status this stage executed.
	Status string `json:"status"`

	// Action is the action type (e.g., "spawn_agent", "advance_status").
	Action string `json:"action"`

	// AgentType is the agent type from the orchestrator action (e.g., "developer").
	AgentType string `json:"agent_type,omitempty"`

	// Provider is the provider used (e.g., "anthropic").
	Provider string `json:"provider,omitempty"`

	// Duration is the wall-clock time for this stage.
	Duration time.Duration `json:"duration_ns"`

	// ExitCode is the agent exit code (0 for non-agent actions).
	ExitCode int `json:"exit_code"`

	// OutputSummary is the captured standard output from the agent process for
	// this stage. It is only populated for successful spawn_agent stages (exit
	// code 0). Use this field for non-verbose display summaries.
	OutputSummary string `json:"output_summary,omitempty"`

	// GateStatus is the T-E34-F05-004 REQ-F-005 operator status projection
	// (worker phase, nested operation, elapsed time, retirement state, result
	// location) for a gate_result_v1 stage, populated from the same
	// gaterun.StatusProjection --resume-run reports. Nil for a legacy stage.
	GateStatus *gaterun.StatusProjection `json:"gate_status,omitempty"`
}

// EntityTransitioner abstracts per-entity-type status transition dispatch.
// It is defined at point of use in this package, following the project convention
// of defining interfaces on the consumer side (.claude/rules/go/patterns.md).
//
// Implementations are provided in internal/cli/commands/run.go as per-entity-type
// adapters dispatching to the correct per-type service.
type EntityTransitioner interface {
	// TransitionStatus transitions the entity to the given target status.
	// opts carries optional force/reason/agent metadata.
	TransitionStatus(ctx context.Context, key string, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)

	// GetNextStatus returns the current status and available next transitions
	// for the entity, along with a terminal flag.
	GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error)
}

// CascadeChildrenService enumerates dispatchable children for cascade actions.
// It is used only by ActionCascade handling.
type CascadeChildrenService interface {
	DescribeDispatchableChildren(ctx context.Context, entityType, key string) (services.CascadeChildrenState, error)
}

// CascadeChildRunner runs a nested child entity through its own controller loop.
type CascadeChildRunner func(ctx context.Context, entityType, key string, opts RunOptions) (*RunResult, error)

// QuestionBlockChecker is the narrow, read-only I-03 gate used by runner
// entry points. It deliberately exposes no Question mutation capability.
type QuestionBlockChecker interface {
	Check(ctx context.Context, candidateType models.EntityType, candidateKey string) (*services.QuestionBlock, error)
}

// QuestionResponseHandoff is the bounded worker result that the parent loop
// persists for a Question responder. The worker supplies only the response
// body; the parent supplies the entity key, lease session, and responder from
// the already-rendered dispatch context.
type QuestionResponseHandoff struct {
	Key             string `json:"-"`
	SessionID       string `json:"-"`
	Responder       string `json:"-"`
	Summary         string `json:"summary"`
	EvidencePointer string `json:"evidence_pointer"`
}

// QuestionResponsePersister is the parent-owned persistence seam for a
// successful Question responder result. It deliberately exposes neither
// claim/release nor generic status mutation, so a child worker cannot own
// Shark lifecycle state.
type QuestionResponsePersister interface {
	PersistQuestionResponse(ctx context.Context, handoff QuestionResponseHandoff) error
}

// QuestionResponsePersisterFunc adapts a function for focused runner tests
// and the CLI wiring adapter.
type QuestionResponsePersisterFunc func(ctx context.Context, handoff QuestionResponseHandoff) error

func (f QuestionResponsePersisterFunc) PersistQuestionResponse(ctx context.Context, handoff QuestionResponseHandoff) error {
	return f(ctx, handoff)
}

// PlaceholderGenerator abstracts template variable generation for different entity types.
// An adapter implementation in run.go dispatches to the correct config.*Placeholders()
// function based on entity type.
type PlaceholderGenerator interface {
	// GeneratePlaceholders returns a map of template variable names to values
	// for the entity identified by key.
	GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error)
}

// PromptAssemblyInput is the fully-rendered workflow action plus metadata
// needed to produce the final host-facing prompt.
type PromptAssemblyInput struct {
	// Instruction is the rendered workflow prompt from the action service.
	Instruction string

	// AgentType is Shark metadata naming the specialist persona to inline.
	AgentType string

	// WorkingDir is the worker directory the parent selected; empty means the
	// worker inherits the parent's directory.
	WorkingDir string

	// Vars are the entity placeholders used by both workflow prompt rendering
	// and agent persona rendering.
	Vars map[string]string
}

// PromptAssembler produces the final prompt sent to an agent dispatcher.
type PromptAssembler interface {
	AssemblePrompt(ctx context.Context, input PromptAssemblyInput) (string, error)
}

// PromptAssemblerFunc adapts a function to PromptAssembler.
type PromptAssemblerFunc func(ctx context.Context, input PromptAssemblyInput) (string, error)

func (f PromptAssemblerFunc) AssemblePrompt(ctx context.Context, input PromptAssemblyInput) (string, error) {
	return f(ctx, input)
}

// RunControllerDeps bundles all dependencies for RunController construction.
// All fields are interfaces to enable mock injection for tests.
type RunControllerDeps struct {
	// Transitioner handles status reads and transitions. Required.
	Transitioner EntityTransitioner

	// Placeholders generates template variables for instruction rendering. Optional.
	// When nil, an empty vars map is passed to GetStatusActionPopulated.
	Placeholders PlaceholderGenerator

	// ActionSvc reads orchestrator action configuration. Required.
	ActionSvc config.ActionService

	// WorkflowSvc provides terminal status detection. Required.
	WorkflowSvc *workflow.Service

	// Dispatchers maps provider name to AgentDispatcher implementation.
	// The "" (empty string) key is the default dispatcher (used when action.Provider is "").
	// Required: must have at least one entry.
	Dispatchers map[string]AgentDispatcher

	// PromptAssembler converts a populated action instruction into the final
	// host-facing prompt. Optional; nil preserves the legacy instruction passthrough.
	PromptAssembler PromptAssembler

	// ChildrenSvc lists dispatchable cascade children. Required when ActionCascade
	// is reachable from this controller.
	ChildrenSvc CascadeChildrenService

	// RunChild dispatches a child entity through a nested RunController. Optional
	// by design for non-cascade entry points.
	RunChild CascadeChildRunner

	// QuestionResponses persists the typed response returned by a Question
	// worker. It is required only for Question spawn_agent stages.
	QuestionResponses QuestionResponsePersister

	// QuestionBlocker qualifies directly linked open blocking Questions before
	// placeholder, action, or worker work. Optional for non-CLI embeddings.
	QuestionBlocker QuestionBlockChecker

	// HarnessResolver resolves harness identity per spec.md REQ-F-002's
	// flag > claim > env > zero precedence (T-E34-F01-003/005), giving
	// `shark run` parity with `shark next` (REQ-F-006). Optional: when nil,
	// the zero identity's three empty keys are injected into vars — never
	// an absent key (D-F01-07).
	HarnessResolver *services.HarnessResolver

	// GateIngest wires the T-E34-F05-004 gate_result_v1 ingestion path.
	// Optional — see GateIngestDeps's doc comment.
	GateIngest *GateIngestDeps

	// Router wires model/class route resolution and step_runs provenance
	// recording (E07-F46 TD-02). Optional; nil preserves direct dispatch.
	Router StepRouter
}

// RunController implements the core orchestration loop: read entity state,
// read orchestrator action, dispatch to agents, gate on exit code, loop until
// terminal/pause/failure.
//
// All dependencies are injected via RunControllerDeps; no global state is used,
// enabling full mock-based testing without a real database or agent processes.
type RunController struct {
	transitioner      EntityTransitioner
	placeholders      PlaceholderGenerator
	actionSvc         config.ActionService
	workflowSvc       *workflow.Service
	dispatchers       map[string]AgentDispatcher
	assembler         PromptAssembler
	childrenSvc       CascadeChildrenService
	runChild          CascadeChildRunner
	questionResponses QuestionResponsePersister
	questionBlocker   QuestionBlockChecker
	harnessResolver   *services.HarnessResolver
	gateIngest        *GateIngestDeps
	router            StepRouter
	stderr            io.Writer // optional test seam; nil writes to os.Stderr
	// reworkCandidate and reworkRecorder are test seams of the repeat guard.
	// Both are nil in production, which uses reworkCandidateDigest.
	reworkCandidate func(context.Context, RunOptions, checkoutPin) (string, error)
	reworkRecorder  func(reworkKey)
}

// NewRunController constructs a RunController with the provided dependencies.
// Panics if any required dependency is nil (Transitioner, ActionSvc, WorkflowSvc).
// Returns a non-nil error if Dispatchers is empty.
func NewRunController(deps RunControllerDeps) (*RunController, error) {
	if deps.Transitioner == nil {
		panic("RunController: Transitioner dependency is required (got nil)")
	}
	if deps.ActionSvc == nil {
		panic("RunController: ActionSvc dependency is required (got nil)")
	}
	if deps.WorkflowSvc == nil {
		panic("RunController: WorkflowSvc dependency is required (got nil)")
	}
	if len(deps.Dispatchers) == 0 {
		return nil, fmt.Errorf("RunController: Dispatchers map must have at least one entry")
	}
	assembler := deps.PromptAssembler
	if assembler == nil {
		assembler = PromptAssemblerFunc(func(_ context.Context, input PromptAssemblyInput) (string, error) {
			return input.Instruction, nil
		})
	}

	return &RunController{
		transitioner:      deps.Transitioner,
		placeholders:      deps.Placeholders,
		actionSvc:         deps.ActionSvc,
		workflowSvc:       deps.WorkflowSvc,
		dispatchers:       deps.Dispatchers,
		assembler:         assembler,
		childrenSvc:       deps.ChildrenSvc,
		runChild:          deps.RunChild,
		questionResponses: deps.QuestionResponses,
		questionBlocker:   deps.QuestionBlocker,
		harnessResolver:   deps.HarnessResolver,
		gateIngest:        deps.GateIngest,
		router:            deps.Router,
	}, nil
}
