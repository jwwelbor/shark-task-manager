package commands

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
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
	EntityKey  string `json:"entity_key"`
	EntityType string `json:"entity_type"`
	Status     string `json:"status"`           // current status of the entity
	Action     string `json:"action"`           // dispatch action (see above)
	AgentType  string `json:"agent_type"`       // agent type to spawn ("" when action != spawn_agent)
	Provider   string `json:"provider"`         // AI provider (e.g., "anthropic", "openai")
	Model      string `json:"model"`            // model override
	Effort     string `json:"effort,omitempty"` // reasoning-effort override (low, medium, high, xhigh)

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

// annotateUnresolvedPlaceholders scans resp.Prompt for surviving `<token>`
// placeholders and records their identities on resp.UnresolvedPlaceholders.
// A non-empty result means the agent will receive literal placeholder text
// instead of the real data value — usually a missing variable in the
// placeholder map or an authoring bug in the template. This used to be
// stderr-only (BUG-3/4); the JSON field is now a structured contract
// alongside the still-unconditional stderr WARN (E32-F07 REQ-F-003).
func annotateUnresolvedPlaceholders(resp NextResponse) NextResponse {
	resp.UnresolvedPlaceholders = templates.UnrenderedTokens(resp.Prompt)
	return resp
}

// warnUnresolvedPlaceholdersToStderr emits the "[shark-stats] WARN" line
// unconditionally when resp.UnresolvedPlaceholders is non-empty, per E32-F07
// REQ-F-003 ("so trial defects are impossible to miss" for operators/harnesses
// watching stderr across many invocations without parsing every JSON response
// body). This is a separate stream from the stdout JSON contract — it does
// not affect --json consumers unless they explicitly merge 2>&1.
func warnUnresolvedPlaceholdersToStderr(resp NextResponse) {
	if len(resp.UnresolvedPlaceholders) > 0 {
		fmt.Fprintf(os.Stderr, "[shark-stats] WARN: %s has %d unresolved placeholders\n", resp.EntityKey, len(resp.UnresolvedPlaceholders))
	}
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
