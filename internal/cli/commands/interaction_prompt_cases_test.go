package commands

// Expected content for the tests in interaction_prompts_test.go.

var crossFeaturePromptCases = []struct {
	name string
	tmpl string
	want []string
}{
	{
		name: "epic design creates canonical interaction map",
		tmpl: "epic/design.md",
		want: []string{
			"interaction-map.md",
			"| ID | Producer feature | Consumer feature(s) | Shape | Payload | Style |",
			"I-## IDs are stable",
			"shape source resolves to a section in architecture.md",
		},
	},
	{
		name: "epic decomposition preserves every interaction wire",
		tmpl: "epic/decomposition.md",
		want: []string{
			"interaction-map.md",
			"every I-## must have a producer feature and at least one consumer feature",
			"no orphan wires",
		},
	},
	{
		name: "feature specification mirrors touched interactions",
		tmpl: "feature/specification.md",
		want: []string{
			"## Cross-feature interactions",
			"Produces",
			"Consumes",
			"Contract tests",
			"Use the I-## IDs verbatim",
		},
	},
	{
		name: "feature test planning designs shared contract tests",
		tmpl: "feature/test_planning.md",
		want: []string{
			"### Cross-feature contract tests (I-##)",
			"The SAME TC is referenced by both producer and consumer features",
			"Tag the TC with the I-## ID",
		},
	},
	{
		name: "feature task generation propagates cross-feature contracts",
		tmpl: "feature/task_generation.md",
		want: []string{
			"## Step 0 - Identify contracts before decomposing",
			"Integration Contracts > Cross-feature",
			"Do NOT invent new CONTRACT-### IDs for cross-feature wires",
		},
	},
	{
		name: "epic feature review validates interaction closure",
		tmpl: "epic/feature_review.md",
		want: []string{
			"### Interaction-map closure (multi-feature epics only)",
			"Producer and consumer cite the SAME shape source",
			"Print interaction-map closure table",
		},
	},
	{
		name: "feature task review validates task mirror",
		tmpl: "feature/task_review.md",
		want: []string{
			"### Integration coverage (STANDARD/COMPLEX only)",
			"Every I-## the feature spec declares under \"Cross-feature interactions\"",
			"contract-test pointer",
		},
	},
	{
		name: "feature qa enforces wiring coverage",
		tmpl: "feature/qa.md",
		want: []string{
			"Wiring coverage matrix",
			"CONTRACT-### and I-## rows",
			"missing or broken I-## contract test",
		},
	},
}

var questionProducerCases = []struct {
	name string
	path string
	cue  string
}{
	{
		name: "architecture template",
		path: "internal/sharkdata/default_data/skills/architecture/context/templates/architecture-doc.md",
		cue:  "material unresolved design decision",
	},
	{
		name: "system design",
		path: "internal/sharkdata/default_data/skills/architecture/workflows/design-system.md",
		cue:  "cross-domain architecture decision",
	},
	{
		name: "backend design",
		path: "internal/sharkdata/default_data/skills/architecture/workflows/design-backend.md",
		cue:  "backend interface or service-boundary decision",
	},
	{
		name: "database design",
		path: "internal/sharkdata/default_data/skills/architecture/workflows/design-database.md",
		cue:  "schema, retention, or migration decision",
	},
	{
		name: "frontend architecture",
		path: "internal/sharkdata/default_data/skills/architecture/workflows/design-frontend.md",
		cue:  "frontend interaction or UX architecture decision",
	},
	{
		name: "security design",
		path: "internal/sharkdata/default_data/skills/architecture/workflows/design-security.md",
		cue:  "security control or risk-acceptance decision",
	},
	{
		name: "aesthetic direction",
		path: "internal/sharkdata/default_data/skills/frontend-design/workflows/commit-to-aesthetic-direction.md",
		cue:  "missing or contested aesthetic direction",
	},
	{
		name: "product vision",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d01-vision.md",
		cue:  "vision, scope, or constraint decision",
	},
	{
		name: "product feasibility",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d04-feasibility.md",
		cue:  "feasibility conclusion or proposed route",
	},
	{
		name: "user insights",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d06-user-insights.md",
		cue:  "research gap that changes a product decision",
	},
	{
		name: "user needs",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d07-user-needs.md",
		cue:  "prioritized user-need decision",
	},
	{
		name: "user personas",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d08-user-personas.md",
		cue:  "persona-priority or trade-off decision",
	},
	{
		name: "journey maps",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d09-journey-maps.md",
		cue:  "journey scope or critical-stage decision",
	},
	{
		name: "test results",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d12-test-results.md",
		cue:  "test-protocol or evidence-routing decision",
	},
	{
		name: "validated designs",
		path: "internal/sharkdata/default_data/skills/product-design/workflows/d14-validated-designs.md",
		cue:  "validated-design verdict or follow-up decision",
	},
	{
		name: "write epic",
		path: "internal/sharkdata/default_data/skills/specification-writing/workflows/write-epic.md",
		cue:  "epic scope or requirement decision",
	},
	{
		name: "feature specification",
		path: "internal/sharkdata/default_data/prompts/feature/specification.md",
		cue:  "requirement or architecture decision",
	},
	{
		name: "refine task requirements",
		path: "internal/sharkdata/default_data/skills/specification-writing/workflows/refine-task-requirements.md",
		cue:  "task requirement or architecture decision",
	},
	{
		name: "decompose epic",
		path: "internal/sharkdata/default_data/prompts/epic/decomposition.md",
		cue:  "feature-boundary or dependency-order decision",
	},
}

var demoProcedurePhrases = map[string][]string{
	"rider router": {
		"/shark-rider demo <epic-key|feature-key|sprint-key> [--draft]",
		"`demo`",
		"`verbs/demo.md`",
	},
	"static help": {
		"demo <epic-key|feature-key|sprint-key> [--draft]",
		"`demo`",
	},
	"demo procedure": {
		"Only epic, feature, and sprint targets are valid",
		"Use the canonical entity key returned by `shark get`",
		"remains below `docs/demos/`",
		"Accept exactly one target and the optional `--draft` flag.",
		"Reject unknown flags,",
		"additional positional arguments, and a missing target.",
		"shark skill get demo-script",
		"shark related-docs list --epic=<epic-key> --json",
		"shark related-docs list --feature=<feature-key> --json",
		"shark sprint get <sprint-key> --json",
		"shark sprint backlog <sprint-key> --all --json",
		"A completed status selects work for review",
		"Demonstrated now",
		"Not demonstrated / pending integration",
		"Accepted risks and overrides",
		"documented existing environment/date-scoped evidence",
		"--draft",
		"Do not invent commands, credentials, deployments, endpoints, or proof",
		"docs/demos/<entity-key>/demo-script.md",
		"docs/demos/<entity-key>/evidence/",
		"shark related-docs add",
		"--epic=<epic-key>",
		"--feature=<feature-key>",
		"sprint reference-note command",
		"shark create note <sprint-key>",
		"--type=reference",
		"script is successfully created",
		"normal deduplication and user confirmation",
		"does not call claim, status-transition, approval, provisioning, or automatic triage commands",
	},
}

type featureMDSite struct {
	label string
	want  string
	avoid string
}

var demoTargetSites = []featureMDSite{
	{
		label: "description (line 5)",
		want:  "turns accepted epic, feature, or sprint evidence into an accurate",
		avoid: "turns accepted epic or feature evidence into an accurate",
	},
	{
		label: "Solution usage line (line 27)",
		want:  "/shark-rider demo <epic-key|feature-key|sprint-key> [--draft]",
		avoid: "/shark-rider demo <epic|feature> [--draft]",
	},
	{
		label: "Impact bullet (line 30)",
		want:  "generated for epic, feature, and sprint scopes",
		avoid: "generated for epic and feature scopes",
	},
	{
		label: "Story 1 (line 41)",
		want:  "demo script for a completed epic, feature, or sprint so that",
		avoid: "demo script for a completed epic or feature so that",
	},
	{
		label: "REQ-F-001 usage example (line 69)",
		want:  "`/shark-rider demo <epic-key>`, `/shark-rider demo <feature-key>`, and `/shark-rider demo <sprint-key>` resolve the documented recipe.",
		avoid: "`/shark-rider demo <epic-key>` and `/shark-rider demo <feature-key>` resolve the documented recipe.",
	},
	{
		label: "Scenario 2 (line 118)",
		want:  "an eligible epic, feature, or sprint whose architecture documentation",
		avoid: "an eligible epic or feature whose architecture documentation",
	},
}

var walkthroughPhrases = map[string][]string{
	"rider router": {"/shark-rider walkthrough <target> [scope]", "entity key or `docs/` path", "`walkthrough`", "`verbs/walkthrough.md`"},
	"static help":  {"walkthrough <entity-key|docs-path> [scope]", "`walkthrough`"},
	"procedure": {
		"shark get <key> --json",
		"shark skill get solution-walkthrough",
		"shark related-docs list --epic=<epic-key> --json",
		"shark question list --status=open --limit=100 --offset=0 --json",
		"shark question list --status=answering --limit=100 --offset=0 --json",
		"shark question list --status=ready_for_resolution --limit=100 --offset=0 --json",
		"increasing `--offset` until a page is short",
		"shark question blocking-for <entity-key> --limit=100 --offset=0 --json",
		"shark related-docs list --question=<key> --json",
		"shark next <question-key>",
		"current_responder",
		"shark claim <question-key> --by=<current-responder> --json",
		"session_id",
		"shark question respond <question-key> --session=<session-id> --responder=<current-responder> --summary=\"<approved answer>\" --evidence-pointer=<durable-record-path>",
		"shark release <question-key> --session=<session-id>",
		"hand the Question to the",
		"infer or impersonate a responder. A response is",
		"document explicitly names",
		"Reviewed and confirmed",
		"docs/product/progress.md",
		"docs/architecture/adr/",
		"shark related-docs add \"Decision Record\" <path> --feature=<feature-key>",
		"shark create note <key> \"Decision record: <path>\" --type=reference",
		"Do not call status-transition, approval, or automatic triage commands.",
		"Do not create a decision record before the operator has resolved that decision.",
	},
}

var breakdownPhrases = map[string][]string{
	"rider router": {
		"/shark-rider breakdown [docs-path] [--output=<docs-path>]",
		"`breakdown`",
		"`verbs/breakdown.md`",
		"confirm, create, and verify approved epics in the same interaction",
		"leave feature decomposition to each epic's Shark workflow",
		"`vision` was removed",
	},
	"static help": {
		"breakdown [docs-path]",
		"`vision` was removed",
		"`breakdown`",
		"smallest coherent portfolio of charter-ready epics",
		"existing epics as an optional cross-check",
		"creates and verifies the epics in the same interaction",
		"stops before feature decomposition",
	},
	"procedure": {
		"/shark-rider breakdown [docs-path] [--output=<docs-path>]",
		"approved epics in the same interaction",
		"shark list --all --json",
		"Do not inspect sprint capacity or velocity",
		"Establish intrinsic scale, then compare when useful",
		"procedure must work when the project has no existing",
		"needs several demonstrable increments",
		"optional secondary drift check",
		"feature count, completed and remaining feature count, and known task count",
		"solely because precedents are absent",
		"Classify each candidate at the smallest plausible Shark level",
		"This classification is routing, not decomposition",
		"below epic",
		"ADR, oracle, benchmark, migration, test harness, research gate, or storage",
		"Do not assume that each source outcome, gate, phase, or heading is an epic",
		"A stable contract alone does",
		"Run the merge challenge",
		"A later delivery wave is not, by itself, an epic boundary",
		"Prefer fewer coherent epics when the evidence is ambiguous",
		"Check portfolio inflation and decomposition readiness",
		"Treat cross-epic contract overhead as a",
		"measurable success criteria",
		"high-level UAT scenarios with observable results",
		"Define the decomposition handoff",
		"stops at charter-ready epics",
		"Do not propose feature titles, feature counts, feature sizes",
		"use `/shark-rider run <epic-key>`",
		"Sprint planning follows task generation",
		"Shark `depends_on` represents a hard completion barrier",
		"Present the proposal and ask for approval",
		"Ask the user whether to create and apply that exact proposal",
		"confirmation before changing Shark state",
		"Do not require a second invocation or a special apply flag",
		"like Rider triage",
		"Create the approved epics",
		"If the refresh changes the approved delta",
		"shark create epic \"<title>\" --size=<label> [--tag=<name>] --description=\"<one-sentence outcome>\" --json",
		"tag_required_for",
		"D01-vision-statement.md",
		"shark skill get assessment references/scope.md",
		"create the first epic only, create all of",
		"## Demoable result",
		"## Sources",
		"shark admin validate",
		"Do not run the new epics",
	},
}

var crossEpicPromptCases = []struct {
	name string
	tmpl string
	want []string
}{
	{
		name: "epic design creates and updates cross-epic maps",
		tmpl: "epic/design.md",
		want: []string{
			"docs/product/cross-epic-integration-map.md",
			"cross-epic-map.md",
			"X-## IDs are stable product-level IDs",
			"Ask the CX designer to review user journey handoffs",
			"X-## is only for cross-epic integrations",
		},
	},
	{
		name: "epic decomposition assigns X rows to features",
		tmpl: "epic/decomposition.md",
		want: []string{
			"Every relevant X-## must be assigned to producer and consumer",
			"Produces: X-##",
			"Consumes: X-##",
			"Keep X-## separate from I-##",
		},
	},
	{
		name: "epic feature review validates X closure",
		tmpl: "epic/feature_review.md",
		want: []string{
			"### Cross-epic integration closure",
			"Every relevant X-## row has producer epic and consumer epic(s) named",
			"Test coverage pointer exists or is explicitly deferred",
		},
	},
	{
		name: "feature specification mirrors X rows",
		tmpl: "feature/specification.md",
		want: []string{
			"## Cross-epic integrations",
			"Use X-## IDs verbatim",
			"Interfaces crossing epic",
			"not I-## or CONTRACT-###",
		},
	},
	{
		name: "feature test planning requires X coverage or deferral",
		tmpl: "feature/test_planning.md",
		want: []string{
			"### Cross-epic integration tests (X-##)",
			"Tag the TC with the X-## ID",
			"explicit deferral recorded in docs/product/progress.md",
		},
	},
	{
		name: "feature task generation keeps X tasks distinct",
		tmpl: "feature/task_generation.md",
		want: []string{
			"Integration Contracts > Cross-epic",
			"Do NOT invent I-## IDs for cross-epic integrations",
			"X-## work in the distinct",
		},
	},
	{
		name: "feature task review validates X task mirrors",
		tmpl: "feature/task_review.md",
		want: []string{
			"Every X-## the feature spec declares under \"Cross-epic integrations\"",
			"Integration Contracts > Cross-epic",
			"missing coverage disposition is FAIL",
		},
	},
	{
		name: "feature code review checks X implementation ownership",
		tmpl: "feature/code_review.md",
		want: []string{
			"one row per CONTRACT-### and I-##",
			"one row per X-## with contract/shape source",
			"coverage pointer or explicit deferral",
		},
	},
	{
		name: "feature qa enforces X wiring coverage",
		tmpl: "feature/qa.md",
		want: []string{
			"Cross-epic X-## integration",
			"include X-## rows with",
			"missing or broken X-## contract test",
		},
	},
}

var crossEpicTemplateCases = []struct {
	name string
	path string
	want []string
}{
	{
		name: "root cross-epic template",
		path: "file_templates/cross-epic-integration-map.md",
		want: []string{
			"| ID | Producer epic | Consumer epic(s) | Integration purpose | Contract / shape source | UX / CX handoff notes | Owning feature | Status | Test coverage pointer |",
			"X-##",
			"Use `X-##` only for cross-epic integrations",
			"Use `I-##` for cross-feature",
		},
	},
	{
		name: "progress template tracks cross-epic map",
		path: "file_templates/progress.md",
		want: []string{
			"## Cross-Epic Integration Map",
			"docs/product/cross-epic-integration-map.md",
			"Last updated:",
			"Updated by:",
			"Latest design decision:",
		},
	},
}
