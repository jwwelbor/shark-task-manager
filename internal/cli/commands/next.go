// Package commands provides CLI command implementations.
//
// This file implements keyed `shark next <entity-key>` dispatch. It returns a
// single dispatch step's metadata and fully-rendered prompt as JSON, then
// exits. Bare `shark next` (no entity key) is invalid — work selection lives
// in `shark plan` (see plan.go). The harness owns the keyed dispatch loop:
//
//	while true:
//	  resp = shark next <key> --json
//	  case resp.action of
//	    spawn_agent -> spawn(resp.agent_type, resp.prompt); shark advance <key>
//	    pause       -> stop, surface to user
//	    archive     -> stop, surface to user
//
// Spec: F2/E3 of E02 (Shark 2.0 — Single-Artifact Consolidation). The output
// JSON shape is the contract between shark and any harness — see NextResponse.
package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"go.opentelemetry.io/otel/trace"
)

// NextResponse is the JSON contract returned by `shark next`. The shape is
// stable; harnesses dispatch on `action` to decide what to do next.
//
// `action` values:
//   - "spawn_agent" — host should spawn an agent of `agent_type` with `prompt`,
//     then call `shark advance <key>` on completion.
//   - "pause" — entity is in a terminal/blocked/wait state for the harness;
//     stop the loop and surface to the user. `prompt` and `agent_type` may be
//     empty.
//   - "archive" — entity has reached an archived state; stop and report.
//   - "error" — see `error` field for context. Reserved for non-fatal advisory
//     errors that the harness should surface; fatal errors come back as a
//     non-zero exit code.
type NextResponse struct {
	EntityKey      string              `json:"entity_key"`
	EntityType     string              `json:"entity_type"`
	Status         string              `json:"status"`                    // current status of the entity
	Action         string              `json:"action"`                    // dispatch action (see above)
	AgentType      string              `json:"agent_type"`                // agent type to spawn ("" when action != spawn_agent)
	Provider       string              `json:"provider"`                  // AI provider (e.g., "anthropic", "openai", "agy")
	Model          string              `json:"model"`                     // model override
	Effort         string              `json:"effort,omitempty"`          // reasoning-effort override (low, medium, high, xhigh)
	Launcher       string              `json:"launcher,omitempty"`        // resolved launcher ("claude", "codex", "agy")
	ModelClass     string              `json:"model_class,omitempty"`     // resolved model class ("deep", "balanced", "fast")
	Route          string              `json:"route,omitempty"`           // canonical chosen route ("<launcher>:<model>")
	RouteSource    string              `json:"route_source,omitempty"`    // precedence source ("flag", "config_step", "workflow_step")
	FallbackRoutes []string            `json:"fallback_routes,omitempty"` // ordered remaining fallback routes
	RouteNotice    string              `json:"route_notice,omitempty"`    // advisory notice (e.g., missing_cli, independence unverified)
	Independence   string              `json:"independence,omitempty"`    // Phase 2 independence verdict (REQ-F-019, REQ-F-025)
	RouteBlock     *routing.RouteBlock `json:"route_block,omitempty"`     // Phase 2 strict independence pause block (REQ-F-019, REQ-F-025)

	// Harness, HarnessVersion, and HarnessModel carry the resolved harness
	// identity (spec.md §3.2 AC-T1) used to branch prompt rendering via the
	// `isHarness`/`isClaude`/`isCodex` template helpers. All three are
	// additive and `omitempty` so a run with no resolvable harness metadata
	// (no claim, no flag, no env var — spec.md AC-04) emits a JSON object
	// byte-identical to today's (REQ-NF-001).
	Harness        string `json:"harness,omitempty"`
	HarnessVersion string `json:"harness_version,omitempty"`
	HarnessModel   string `json:"harness_model,omitempty"`

	// ResultContract is the REQ-F-006 resolved worker-result contract for
	// the current step: "legacy" or "gate_result_v1". Always populated
	// (never omitted) so both the core runner and Rider consume the exact
	// same resolved value instead of deriving it independently.
	ResultContract string `json:"result_contract"`

	// OutcomeRoles maps each of the current step's configured outcome keys
	// to its REQ-F-006 semantic role. Empty/omitted for a "legacy" step.
	OutcomeRoles map[string]gateresult.OutcomeRole `json:"outcome_roles,omitempty"`

	Prompt string `json:"prompt"` // fully-rendered, skill-inlined prompt

	// PromptSHA256 is the hex-encoded SHA-256 digest of the exact Prompt bytes
	// (REQ-F-011). It is computed once, immediately after assembleDispatchPrompt,
	// over the fully assembled prompt — including the ownership preamble and
	// agent body (D-004) — so it always matches what --prompt-out writes and
	// what the harness actually spawns the worker with. Empty and omitted from
	// the wire when the response carries no prompt (pause/archive/fork).
	PromptSHA256 string `json:"prompt_sha256,omitempty"`

	// PromptBytes is len(Prompt) in bytes, computed alongside PromptSHA256 from
	// the same materialized string. runNext's OTel prompt_bytes span attribute
	// reuses this value rather than recomputing len(Prompt) a second time
	// (REQ-NF-007: a single SHA-256 pass, computed once per response).
	PromptBytes int `json:"prompt_bytes,omitempty"`

	// ResolvedVia records the parent entity keys the engine traversed when
	// `shark next` was called on a parent whose status mapped to action
	// "cascade". The harness never receives "cascade" on the wire — the
	// engine recurses internally and returns the eventual dispatch step.
	// resolved_via is the audit trail so the harness can understand what
	// got skipped through. Empty when no cascade happened.
	ResolvedVia []string `json:"resolved_via,omitempty"`

	// UnresolvedPlaceholders lists the `<token>` names still present in
	// Prompt after rendering (e.g. "<task_id>"). A non-empty list means the
	// agent will receive literal placeholder text instead of real data —
	// usually a missing variable in the placeholder map or an authoring bug
	// in the template. Empty when the prompt fully rendered (BUG-3/4: this
	// used to be stderr-only, which machine consumers had to parse out of an
	// unstructured log line; it is now part of the stable JSON contract too.
	// The stderr WARN line is still emitted unconditionally per E32-F07
	// REQ-F-003 — this field doesn't replace it, it gives structured
	// consumers the token identities without scraping stderr).
	UnresolvedPlaceholders []string `json:"unresolved_placeholders,omitempty"`

	Error string `json:"error,omitempty"`

	// QuestionBlock is the optional, compact I-03 handoff for a directly
	// linked open blocking Question. It is omitted from ordinary next output.
	QuestionBlock *services.QuestionBlock `json:"question_block,omitempty"`

	// ReworkStop is the native rework stop decision; present only when it
	// pauses dispatch (E42-F02 REQ-F-005).
	ReworkStop *runner.ReworkStop `json:"rework_stop,omitempty"`

	// CurrentResponder is the derived Question responder identity needed by a
	// host to claim and record a routed Question response. It is omitted for
	// other entity types and Questions without a pending responder.
	CurrentResponder string `json:"current_responder,omitempty"`

	// selection is an unexported carrier used to return a hierarchy selection
	// through the shared NextResponse type instead of the plain wire shape
	// above: `shark plan` sets it for a one-level selection, and keyed
	// `shark next` sets it when cascade stops at a fork. Unexported, so JSON
	// marshaling of NextResponse itself is unaffected.
	selection *HierarchyPlanSelectionResponse
}

const nextCommandHelp = `Return the next dispatch step for the given entity as JSON, then exit.

An entity key is required. Bare 'shark next' (no key) is invalid — use
'shark plan' to select an epic, hierarchy tier, or standalone-collection root
to work next.

Unlike 'shark run', which executes the full dispatch loop in-process,
'shark next <entity-key>' returns a single step and lets the harness drive the loop.
This is the canonical entry point for harness-side dispatch in Shark 2.0.
While resolving the dispatch, the engine may auto-advance cascade-complete
parents or agentless advance_status placeholders. Automatic exits from
parking steps stop with an error; inspect status history and resume explicitly.

Keyed dispatch JSON shape:
  {
    "entity_key":   "<key>",
    "entity_type":  "task" | "feature" | "epic" | "bug" | "change" | "tech_debt" | "question",
    "status":       "<current status>",
    "action":       "spawn_agent" | "pause" | "archive",
    "agent_type":   "<agent type if action=spawn_agent>",
    "provider":     "<provider>",
    "model":        "<model override>",
    "prompt":       "<fully-rendered, skill-inlined prompt>",
    "prompt_sha256": "<hex sha256 of the exact prompt bytes>",
    "prompt_bytes":  <byte length of the exact prompt>,
    "unresolved_placeholders": ["<token>", ...]  // omitted when empty
  }

Cascade fork JSON shape (the default when tied candidates survive):
  {
    "mode":               "hierarchy_selection",
    "action":             "parallel_candidates",
    "root_key":           "<requested parent key>",
    "root_type":          "epic" | "feature",
    "selection_reason":   "<why this tier was selected>",
    "resolved_via":       ["<traversed parent key>", ...],
    "parallel_execution": "available",
    "entities":           [{"entity_key": "<child key>", "entity_type": "<type>"}, ...]
  }
This read-only selection does not claim candidates and does not include a worker
prompt. Choose one or more candidates, then call 'shark next <child-key>' for
each chosen key. Pass --sequential to collapse a surviving fork to its first
eligible candidate.

Examples:
  shark next E07-F01-001              # JSON dispatch step for a task
  shark next E07-F01                  # Feature
  shark next E07                      # Epic

Errors:
  - No entity key       → exit 1, see 'shark plan'
  - Unknown entity key  → exit 1
  - Entity in a state with no orchestrator action → action="pause" (not error)
	  - Internal failure rendering the prompt → exit 2 with stderr context`

var nextCmd = newNextCommand()

func newNextCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "next <entity-key>",
		Short: "Get the next entity dispatch step as JSON",
		Long:  nextCommandHelp,
		Args:  requireNextEntityKey,
		RunE:  runNext,
	}
	// Flags are registered on the *cobra.Command instance here, inside the
	// constructor, rather than in init() against the package-level nextCmd
	// singleton — so every newNextCommand() construction, including the
	// fresh instances CLI tests build to swap in mocked adapters, carries a
	// complete, self-contained flag set (spec.md §3.3).
	cmd.Flags().Bool(
		"sequential",
		false,
		"Collapse a keyed-next fork to its first eligible candidate",
	)
	cmd.Flags().String(
		"prompt-out",
		"",
		"Write the exact UTF-8 prompt bytes to <path> (no trailing newline); fails loudly if the target is unwritable",
	)
	cmd.Flags().String("workdir", "", "Validate the intended worker working directory for bug dispatch")
	cmd.Flags().String(
		"harness",
		"",
		"Override the resolved harness type (e.g. claude, codex); wins over the active claim and SHARK_HARNESS",
	)
	cmd.Flags().String(
		"harness-version",
		"",
		"Override the resolved harness version; wins over the active claim and SHARK_HARNESS_VERSION",
	)
	cmd.Flags().String(
		"harness-model",
		"",
		"Override the resolved harness model; wins over the active claim and SHARK_HARNESS_MODEL",
	)
	cmd.Flags().Bool(
		"benchmark-catalog-effort",
		false,
		"Preserve exact catalog effort casing for opted-in Codex/OpenAI benchmark dispatches",
	)
	cmd.Flags().String(
		"route",
		"",
		"Override the resolved model class or <launcher>:<model> route for this step",
	)
	cmd.Flags().String(
		"allow-same-model",
		"",
		"Allow a colliding --route on an independent_of review step with an audit reason (1..500 UTF-8 bytes; requires --route)",
	)
	return cmd
}

// requireNextEntityKey rejects bare `shark next` before any portfolio,
// planning, or dispatch service is constructed. An entity key is mandatory —
// work selection lives in `shark plan`.
func requireNextEntityKey(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return errors.New("shark next requires an entity key (e.g. \"shark next E07-F01-001\"); use \"shark plan\" to select what to work on next")
	}
	return cobra.ExactArgs(1)(cmd, args)
}

func init() {
	// Flags are registered inside newNextCommand() itself (see there) so
	// every constructed instance — including fresh test instances — is
	// self-contained; init() only wires the package singleton into the root
	// command.
	cli.RootCmd.AddCommand(nextCmd)
}

// harnessOverrideFromFlags reads the --harness/--harness-version/
// --harness-model flags into a HarnessIdentity override (spec.md §3.3). Flag
// values are normalized and validated against the shared claim-field contract
// before precedence resolution (D-F01-04 / REQ-NF-004).
func harnessOverrideFromFlags(cmd *cobra.Command) (services.HarnessIdentity, error) {
	harnessType, err := cmd.Flags().GetString("harness")
	if err != nil {
		return services.HarnessIdentity{}, fmt.Errorf("read --harness flag: %w", err)
	}
	harnessVersion, err := cmd.Flags().GetString("harness-version")
	if err != nil {
		return services.HarnessIdentity{}, fmt.Errorf("read --harness-version flag: %w", err)
	}
	harnessModel, err := cmd.Flags().GetString("harness-model")
	if err != nil {
		return services.HarnessIdentity{}, fmt.Errorf("read --harness-model flag: %w", err)
	}
	override := services.HarnessIdentity{Type: harnessType, Version: harnessVersion, Model: harnessModel}.Normalized()
	if err := override.Validate(); err != nil {
		return services.HarnessIdentity{}, fmt.Errorf("validate harness override: %w", err)
	}
	return override, nil
}

func validateNextWorkdir(ctx context.Context, entityType, workdir string) error {
	bugGateWorkflow := entityType == "bug" && cli.GetWorkflowService().ForLevel("bug").GetWorkflow().GetResultContract("development") == configworkflow.ResultContractGateResultV1
	if workdir != "" || bugGateWorkflow {
		if entityType != "bug" {
			return fmt.Errorf("--workdir is only supported for bug dispatch")
		}
		root, err := cli.FindProjectRoot()
		if err != nil {
			return fmt.Errorf("locate parent project: %w", err)
		}
		if err := runner.ValidateBugWorkingDir(ctx, root, workdir); err != nil {
			return err
		}
	}

	return nil
}

func writeNextPrompt(cmd *cobra.Command, prompt string) error {
	path, err := cmd.Flags().GetString("prompt-out")
	if err != nil {
		return fmt.Errorf("read --prompt-out flag: %w", err)
	}
	if path == "" {
		return nil
	}
	if err := os.WriteFile(path, []byte(prompt), 0o644); err != nil {
		return fmt.Errorf("failed to write --prompt-out file %q: %w", path, err)
	}
	return nil
}

func runNext(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()

	// Start a span for this dispatch step so harness-side operators can
	// trace prompt rendering latency and catch unresolved placeholder leaks
	// per-dispatch. When OTel is disabled the tracer is a noop and all span
	// calls compile away to sub-microsecond stubs.
	tracer := cli.GetTracer("shark.cli")
	ctx, span := tracer.Start(ctx, "shark.next")
	defer span.End()

	// Step 1: Parse and detect entity type. requireNextEntityKey already
	// rejected a bare invocation, so args[0] is guaranteed to be present.

	entityType, normalizedKey, err := ParseGetArgs(args)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("invalid entity key %q: %w", args[0], err)
	}
	workdir, err := cmd.Flags().GetString("workdir")
	if err != nil {
		return err
	}
	if err := validateNextWorkdir(ctx, entityType, workdir); err != nil {
		return err
	}

	adapters, err := configureNextDispatch(ctx, cmd, span, workdir)
	if err != nil {
		return err
	}

	resp, err := resolveNext(ctx, adapters, entityType, normalizedKey, 0)
	if err != nil {
		return reportNextResolutionError(span, entityType, normalizedKey, err)
	}

	return renderNextDispatch(cmd, span, entityType, normalizedKey, resp)
}

func reportNextResolutionError(span trace.Span, entityType, normalizedKey string, err error) error {
	// Unrendered agent-body tokens surface here via the per-step
	// RenderAndLintAgentBody pass inside attachAgentBody. Action-prompt
	// content is no longer post-render scanned because action prompts
	// legitimately use `<...>` as instructional prose (e.g.
	// `<enhancement-feature>`, `<findings>`); only the agent body
	// region — substituted by RenderAgentBody, which is silent on miss —
	// needs the loudness guarantee.
	var tokErr *templates.UnrenderedTokenError
	if errors.As(err, &tokErr) {
		span.SetStatus(codes.Error, err.Error())
		span.SetAttributes(
			attribute.String("entity_key", normalizedKey),
			attribute.String("entity_type", entityType),
			attribute.String("exit_status", "error"),
		)
		fmt.Fprintf(os.Stderr, "[shark next] %s (entity %s)\n", tokErr.Error(), normalizedKey)
		return cli.NewSilentExitError(3, tokErr)
	}
	span.SetStatus(codes.Error, err.Error())
	span.SetAttributes(
		attribute.String("entity_key", normalizedKey),
		attribute.String("entity_type", entityType),
		attribute.String("exit_status", "error"),
	)
	return err
}

func renderNextDispatch(cmd *cobra.Command, span trace.Span, entityType, normalizedKey string, resp NextResponse) error {
	// Fan-out stopped at a fork: emit the candidate tier instead of a single
	// dispatch step. A fork carries no prompt — it is a selection surface, so
	// the placeholder/agent-body annotation below does not apply.
	if resp.selection != nil {
		span.SetAttributes(
			attribute.String("entity_key", normalizedKey),
			attribute.String("entity_type", entityType),
			attribute.String("action", resp.selection.Action),
			attribute.String("selection_reason", resp.selection.SelectionReason),
			attribute.Int("candidates", len(resp.selection.Entities)),
			attribute.String("exit_status", "ok"),
		)
		return outputHierarchyPlanSelectionJSON(*resp.selection)
	}

	// Record per-dispatch span attributes so traces capture the full
	// dispatch decision for this entity step.
	resp = annotateUnresolvedPlaceholders(resp)

	// --prompt-out: write the exact prompt bytes the wire response carries, no
	// trailing newline. Written before the JSON response is emitted so an
	// unwritable target fails loudly (non-zero exit, no success output)
	// instead of silently skipping the write (REQ-F-011/AC-013).
	if err := writeNextPrompt(cmd, resp.Prompt); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	span.SetAttributes(
		attribute.String("entity_key", resp.EntityKey),
		attribute.String("entity_type", resp.EntityType),
		attribute.String("status", resp.Status),
		attribute.String("action", resp.Action),
		attribute.String("agent_type", resp.AgentType),
		attribute.String("model", resp.Model),
		// harness (not harness_version/harness_model) is added as a span
		// attribute per spec.md §5: the harness type is a small, bounded
		// vocabulary ("claude", "codex", ...), while version/model are
		// free-text and would risk unbounded attribute cardinality.
		attribute.String("harness", resp.Harness),
		attribute.Int("prompt_bytes", resp.PromptBytes),
		attribute.Int("unresolved_placeholders", len(resp.UnresolvedPlaceholders)),
		attribute.String("exit_status", "ok"),
	)
	warnUnresolvedPlaceholdersToStderr(resp)

	return outputNextJSON(resp)
}

// outputNextJSON marshals the response. `shark next` always emits JSON to
// stdout — the global --json flag is implicit. We do not honor a non-JSON
// output mode because the entire purpose of this command is the JSON contract.
func outputNextJSON(resp NextResponse) error {
	out, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal next response: %w", err)
	}
	fmt.Println(string(out))
	return nil
}
