package commands

import (
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

// attachAgentBody inlines the agent persona / config above the rendered
// instruction prompt, separated by a horizontal rule. Per the 2026-05-10
// rendering-model decision, the response from `shark next` should be
// self-contained so the harness can spawn the agent without resolving agent
// files from its own filesystem.
//
// Graceful degradation: when agentType is empty, the data root is unknown
// (non-bundle prompt mode), or the agent file doesn't exist, the
// original prompt is returned unchanged — the harness can still spawn the
// agent by type if it has a local copy.
//
// Placeholder rendering: agent files use kebab-case tokens like `<task-id>`
// that the instruction-template engine (Go templates, snake_case) doesn't
// touch — RenderAndLintAgentBody closes that gap before concatenation and
// fails loudly on any surviving `<token>` (the lint scoped to the agent
// body region so action-prompt prose using `<...>` is not falsely flagged).
func attachAgentBody(prompt, agentType string, vars map[string]string) (string, error) {
	if agentType == "" {
		return prompt, nil
	}
	root := templates.GetOrchestratorEngine().IncludeRoot()
	body, ok := LoadAgentBodyForInline(root, agentType)
	if !ok {
		return prompt, nil
	}
	rendered, err := templates.RenderAndLintAgentBody(body, agentType, vars)
	if err != nil {
		return "", err
	}
	return rendered + "\n\n---\n\n" + prompt, nil
}

// workerOwnershipPreamble is a Go constant rather than a prompt/template file
// on purpose: it is Shark's own governance layer, not workflow content, so it
// must stay outside the project-editable shark-data/ prompt, agent, and
// override resolution path — nothing a workflow author writes can shadow,
// override, or template-render it away. assembleDispatchPrompt prepends it
// ahead of the agent persona and rendered prompt for the same reason: it must
// win over both, unconditionally. See PR #126 (b78be99a), which paired this
// runtime-enforced half of the worker/parent-loop contract with the
// configurable outcome-resolution half in skills/shark/verbs/run.md.
const workerOwnershipPreamble = `PARENT LOOP OWNERSHIP CONTRACT:
- You are a spawned worker inside a Shark parent-run loop.
- Do NOT run Shark workflow-state commands against the entity this prompt dispatched you for.
- Never run against the dispatched entity: shark claim, shark heartbeat, shark release, shark status advance, shark status set, shark task next-status, shark task set-status, shark feature next-status, or shark epic next-status.
- Exception: if the workflow prompt below explicitly makes you an orchestration loop over OTHER entities (e.g. a sprint step iterating "shark sprint next" and dispatching each child), driving those child entities is the requested work — the prohibition above still applies to the dispatched entity itself.
- Operate in single-worker mode by default. Do NOT spawn or delegate to additional host-native subagents, agent teams, or external AI CLIs unless the workflow prompt explicitly tells you to run a multi-agent skill or recipe.
- If the bundled agent persona describes broader coordination behavior, treat that as background context only. This contract and the concrete workflow prompt override it for the current dispatched step.
- Complete the requested work, write the requested artifacts, then stop and clearly report the recommended outcome and any follow-up guidance for the parent loop.
- "Stop" means your involvement in this dispatch ends there, not just that you pause between tool calls: once you have reported your final result, take no further actions of any kind. Do not keep investigating, do not act on adjacent issues you noticed, and do not resume any work — on this entity or anything else you touched — unless the parent sends you a new, explicit instruction. Noticing something else worth doing is a reason to name it in your report, never a reason to keep going.
- If this dispatch is likely to take more than roughly 15 minutes (a substantial implementation, a live-LLM capture/recapture, a long test or build run), send the parent a brief progress check-in at that cadence even though the work isn't done — what's finished, what's in progress, and whether you're blocked. The parent cannot tell "still working normally" from "stalled" without these; going silent until a single final report is not acceptable for a long-running dispatch.
- The parent loop owns the dispatched entity's lease and workflow transitions.
- A ` + "`skills/<name>/<path>`" + ` reference (with or without a ` + "`shark-data/`" + ` prefix) names bundled Shark content, not a file in this project: read it with ` + "`shark skill get <name> <path>`" + `. ` + "`shark-rider`" + ` is the exception: it is installed in the host, not bundled.`

// assembleDispatchPrompt is the final Shark-owned prompt assembly step shared
// by `shark next` and `shark run`: take the already-rendered workflow prompt,
// inline the Shark specialist persona, and return the exact prompt the host
// execution primitive should receive.
func assembleDispatchPrompt(prompt, agentType string, vars map[string]string) (string, error) {
	if vars == nil {
		vars = map[string]string{}
	}
	templates.AugmentPlaceholderAliases(vars)
	attached, err := attachAgentBody(prompt, agentType, vars)
	if err != nil {
		return "", err
	}
	return workerOwnershipPreamble + "\n\n---\n\n" + attached, nil
}

// LoadAgentBodyForInline resolves <root>/agents/<type>.md (with overrides/
// preference) via the engine's IncludeResolver and returns its content with
// any YAML frontmatter stripped. Returns (content, true) on success;
// ("", false) when root is empty (legacy mode), the file is missing, or any
// resolution error occurs.
//
// Exported for testability — callers in non-test code use the
// GetOrchestratorEngine().IncludeRoot() value as the root.
func LoadAgentBodyForInline(root, agentType string) (string, bool) {
	if agentType == "" {
		return "", false
	}
	// NewIncludeResolverWithEmbed falls back to the embedded canonical tree
	// when root is empty (zero-config mode) or a file is absent on disk.
	resolver := templates.NewIncludeResolverWithEmbed(root)
	// Construct a synthetic include directive and let the resolver do the
	// path / override / frontmatter-strip work. Reusing the resolver keeps
	// behavior identical to {{include: agents/<type>.md}} when an author
	// writes it explicitly in a prompt template.
	directive := fmt.Sprintf("{{include: agents/%s.md}}", agentType)
	resolved, err := resolver.Resolve(directive)
	if err != nil {
		// Non-fatal: agent file may legitimately not exist (e.g., legacy
		// projects mid-migration). Log to stderr for diagnostics but do
		// not fail the dispatch step.
		fmt.Fprintf(os.Stderr, "[shark next] agent body inline skipped for %q: %v\n", agentType, err)
		return "", false
	}
	resolved = strings.TrimSpace(resolved)
	if resolved == "" {
		return "", false
	}
	return resolved, true
}
