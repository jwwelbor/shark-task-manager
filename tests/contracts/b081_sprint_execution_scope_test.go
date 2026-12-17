package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const b081DispatchCall = "/shark-rider run {ENTITY_KEY}"

var b081InvalidSelectionShapeCases = []struct {
	name    string
	markers []string
}{
	{
		name: "non-array parallel candidates",
		markers: []string{
			"if SPRINT_SELECTION.entities is not a JSON array:",
			"report the candidate collection is invalid",
			`LOOP_OUTCOME = "paused"`,
			"break",
			b081DispatchCall,
		},
	},
	{
		name: "empty parallel candidates",
		markers: []string{
			"if SPRINT_SELECTION.entities is empty:",
			"report unexpected output and include \"sprint drain was not verified\"",
			`LOOP_OUTCOME = "paused"`,
			"break",
			b081DispatchCall,
		},
	},
	{
		name: "unknown action",
		markers: []string{
			"report the unexpected selection action",
			`LOOP_OUTCOME = "paused"`,
			"break",
			b081DispatchCall,
		},
	},
	{
		name: "missing selected entity",
		markers: []string{
			"if SELECTED_ENTITY is null:",
			"No dispatchable entity was selected; sprint drain was not verified.",
			`LOOP_OUTCOME = "paused"`,
			"break",
			b081DispatchCall,
		},
	},
	{
		name: "selected entity is not an object",
		markers: []string{
			"if SELECTED_ENTITY is not a JSON object:",
			"report the selected entity is invalid",
			`LOOP_OUTCOME = "paused"`,
			"break",
			b081DispatchCall,
		},
	},
	{
		name: "selected entity key is invalid",
		markers: []string{
			"if SELECTED_ENTITY.key is missing, is not a string, empty, or whitespace-only:",
			"report the selected entity key is invalid",
			`LOOP_OUTCOME = "paused"`,
			"break",
			b081DispatchCall,
		},
	},
}

func readF12Authored(t *testing.T, relPath string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
	require.NoError(t, err)
	return string(content)
}

func requireF12Contains(t *testing.T, content, surface string, markers ...string) {
	t.Helper()
	normalized := strings.Join(strings.Fields(content), " ")
	for _, marker := range markers {
		if !strings.Contains(normalized, strings.Join(strings.Fields(marker), " ")) {
			t.Errorf("%s must contain %q", surface, marker)
		}
	}
}

func requireF12Excludes(t *testing.T, content, surface string, forbidden ...string) {
	t.Helper()
	normalized := strings.Join(strings.Fields(content), " ")
	for _, marker := range forbidden {
		if strings.Contains(normalized, strings.Join(strings.Fields(marker), " ")) {
			t.Errorf("%s must not contain retired or prohibited contract %q", surface, marker)
		}
	}
}

func requireF12Ordered(t *testing.T, content, surface string, markers ...string) {
	t.Helper()
	normalized := strings.Join(strings.Fields(content), " ")
	previous := -1
	for _, marker := range markers {
		needle := strings.Join(strings.Fields(marker), " ")
		index := strings.Index(normalized, needle)
		if index < 0 {
			t.Errorf("%s must contain ordered marker %q", surface, marker)
			continue
		}
		if index <= previous {
			t.Errorf("%s must place %q after its preceding guard", surface, marker)
		}
		previous = index
	}
}

func TestB081RunSprintWorkflowMirrorsAndValidatesSelection(t *testing.T) {
	canonicalPath := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	canonicalWorkflow := readF12Authored(t, canonicalPath)
	requireF12Contains(t, canonicalWorkflow, canonicalPath,
		"NEXT_CMD = \"shark plan {SPRINT_KEY} --json\"",
		"NEXT_CMD = \"shark plan {SPRINT_KEY} --agent={AGENT_FILTER} --json\"",
		"if the parsed response root is not a JSON object:",
		"if SPRINT_SELECTION.entities is not a JSON array:",
		"SPRINT_SELECTION.action == \"select_item\"",
		"SPRINT_SELECTION.action == \"parallel_candidates\"",
		"SELECTED_ENTITY = SPRINT_SELECTION.entities[0]  # first item in selector order",
		"SELECTED_ENTITY.key is missing, is not a string, empty, or whitespace-only")
	requireF12Excludes(t, canonicalWorkflow, canonicalPath, "shark sprint next {SPRINT_KEY}")
	requireF12Ordered(t, canonicalWorkflow, canonicalPath,
		"Parse JSON response as SPRINT_SELECTION.",
		"if the parsed response root is not a JSON object:",
		"if SPRINT_SELECTION.sprint_key is missing:",
		"if SPRINT_SELECTION.action == \"select_item\":")
}

func TestB081RunSprintSelectItemAssignsAndDispatchesSelectedKey(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)

	requireF12Ordered(t, workflow, path,
		"if SPRINT_SELECTION.action == \"select_item\":",
		"SELECTED_ENTITY = SPRINT_SELECTION.entity",
		"if SELECTED_ENTITY is null:",
		"if SELECTED_ENTITY is not a JSON object:",
		"if SELECTED_ENTITY.key is missing, is not a string, empty, or whitespace-only:",
		"ENTITY_KEY = SELECTED_ENTITY.key",
		b081DispatchCall)
}

func TestB081RunSprintParallelCandidateDispatchesFirstSelectedKey(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)
	parallelStart := strings.Index(workflow, "else if SPRINT_SELECTION.action == \"parallel_candidates\":")
	require.NotEqual(t, -1, parallelStart, "workflow must handle parallel candidates")
	requireF12Ordered(t, workflow[parallelStart:], path,
		"else if SPRINT_SELECTION.action == \"parallel_candidates\":",
		"if SPRINT_SELECTION.entities is not a JSON array:",
		"if SPRINT_SELECTION.entities is empty:",
		"SELECTED_ENTITY = SPRINT_SELECTION.entities[0]  # first item in selector order",
		"if SELECTED_ENTITY is null:",
		"if SELECTED_ENTITY is not a JSON object:",
		"if SELECTED_ENTITY.key is missing, is not a string, empty, or whitespace-only:",
		"ENTITY_KEY = SELECTED_ENTITY.key",
		b081DispatchCall)
}

func TestB081RunSprintMalformedAndPausedSelectionStopBeforeDispatch(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)
	dispatch := b081DispatchCall

	requireF12Ordered(t, workflow, path,
		"if the command fails or the response is malformed:",
		`LOOP_OUTCOME = "paused"`,
		"break",
		"if the parsed response root is not a JSON object:",
		"if SPRINT_SELECTION.sprint_key is missing:",
		dispatch)
	rootGuardStart := strings.Index(workflow, "if the parsed response root is not a JSON object:")
	require.NotEqual(t, -1, rootGuardStart, "workflow must reject a non-object JSON root")
	requireF12Ordered(t, workflow[rootGuardStart:], path,
		"if the parsed response root is not a JSON object:",
		`LOOP_OUTCOME = "paused"`,
		"break",
		"if SPRINT_SELECTION.sprint_key is missing:",
		dispatch)
	sprintKeyStart := strings.Index(workflow, "if SPRINT_SELECTION.sprint_key is missing:")
	sprintMismatchStart := strings.Index(workflow, "if SPRINT_SELECTION.sprint_key != SPRINT_KEY:")
	require.NotEqual(t, -1, sprintKeyStart, "workflow must reject a missing selected sprint key")
	require.Greater(t, sprintMismatchStart, sprintKeyStart, "the missing-key guard must precede the identity comparison")
	requireF12Ordered(t, workflow[sprintKeyStart:sprintMismatchStart], path,
		"if SPRINT_SELECTION.sprint_key is missing:",
		`LOOP_OUTCOME = "paused"`,
		"break")
	pauseStart := strings.Index(workflow, "if SPRINT_SELECTION.action == \"pause\":")
	selectStart := strings.Index(workflow, "if SPRINT_SELECTION.action == \"select_item\":")
	require.NotEqual(t, -1, pauseStart, "workflow must validate a pause against the full assignment set")
	require.Greater(t, selectStart, pauseStart, "the select-item branch must follow pause validation")
	pauseBranch := workflow[pauseStart:selectStart]
	requireF12Contains(t, pauseBranch, path,
		"shark sprint backlog {SPRINT_KEY} --view=ordered --all --json",
		"LOOP_OUTCOME = \"drained\"")
	requireF12Excludes(t, pauseBranch, path, dispatch)
}

func TestB081RunSprintInvalidSelectionShapesStopBeforeDispatch(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)
	for _, testCase := range b081InvalidSelectionShapeCases {
		t.Run(testCase.name, func(t *testing.T) {
			start := strings.Index(workflow, testCase.markers[0])
			require.NotEqual(t, -1, start, "workflow must contain the %s guard", testCase.name)
			requireF12Ordered(t, workflow[start:], path, testCase.markers...)
		})
	}
}

func TestB081RunSprintIdentityMismatchesStopBeforeDispatch(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)
	dispatch := b081DispatchCall

	sprintMismatch := strings.Index(workflow, "if SPRINT_SELECTION.sprint_key != SPRINT_KEY:")
	require.NotEqual(t, -1, sprintMismatch, "workflow must validate the selected sprint identity")
	requireF12Ordered(t, workflow[sprintMismatch:], path,
		"if SPRINT_SELECTION.sprint_key != SPRINT_KEY:",
		"report the selected sprint key mismatch",
		`LOOP_OUTCOME = "paused"`,
		"break",
		dispatch)
	entityMismatch := strings.Index(workflow, "if SELECTED_ENTITY.sprint_key != SPRINT_KEY:")
	require.NotEqual(t, -1, entityMismatch, "workflow must validate the selected entity sprint identity")
	requireF12Ordered(t, workflow[entityMismatch:], path,
		"if SELECTED_ENTITY.sprint_key != SPRINT_KEY:",
		"report the selected entity sprint key mismatch",
		`LOOP_OUTCOME = "paused"`,
		"break",
		dispatch)
}

func TestB081RunSprintCanonicalizesLowercaseInputBeforeSelection(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)

	requireF12Contains(t, workflow, path, "Case-insensitive (accept `s001` as `S001`).")
	requireF12Ordered(t, workflow, path,
		"shark get {SPRINT_KEY} --json",
		"`key` — canonical sprint key (use this for all subsequent calls)",
		"Set `SPRINT_KEY = key` before continuing so later identity checks use the canonical form.",
		"NEXT_CMD = \"shark plan {SPRINT_KEY} --json\"",
		"if SPRINT_SELECTION.sprint_key != SPRINT_KEY:")
}

func TestB081RunSprintIterationCapNoticeRequiresValidSelection(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)
	capGuard := "if LOOP_OUTCOME == \"running\" and ITERATION >= MAX_ITERATIONS and SELECTED_ENTITY is not null:"

	requireF12Ordered(t, workflow, path,
		"SELECTED_ENTITY = SPRINT_SELECTION.entity",
		"ENTITY_KEY = SELECTED_ENTITY.key",
		"/shark-rider run {ENTITY_KEY}",
		capGuard,
		"Print cap notice:")
	loopStart := strings.Index(workflow, "while ITERATION < MAX_ITERATIONS:")
	require.NotEqual(t, -1, loopStart, "workflow must define the bounded pull-loop")
	loop := workflow[loopStart:]
	failureStart := strings.Index(loop, "if the command fails or the response is malformed:")
	pauseStart := strings.Index(loop, "if SPRINT_SELECTION.action == \"pause\":")
	require.NotEqual(t, -1, failureStart, "workflow must handle malformed selector responses")
	require.Greater(t, pauseStart, failureStart, "pause validation must follow selector error handling")
	requireF12Ordered(t, loop[failureStart:pauseStart], path,
		"if the command fails or the response is malformed:",
		`LOOP_OUTCOME = "paused"`,
		"break")
	selectStart := strings.Index(loop[pauseStart:], "if SPRINT_SELECTION.action == \"select_item\":")
	require.NotEqual(t, -1, selectStart, "workflow must continue to the select-item branch after pause validation")
	pauseBranch := loop[pauseStart : pauseStart+selectStart]
	requireF12Contains(t, pauseBranch, path,
		"shark sprint backlog {SPRINT_KEY} --view=ordered --all --json",
		`LOOP_OUTCOME = "drained"`)
	dispatchAt := strings.Index(loop, "/shark-rider run {ENTITY_KEY}")
	capAt := strings.Index(loop, capGuard)
	require.Greater(t, capAt, dispatchAt, "the iteration cap must be evaluated after dispatch")
	invalidKeyStart := strings.Index(workflow, "if SELECTED_ENTITY.key is missing, is not a string, empty, or whitespace-only:")
	require.NotEqual(t, -1, invalidKeyStart, "workflow must validate the selected entity key")
	invalidKeyEnd := strings.Index(workflow[invalidKeyStart:], "if SELECTED_ENTITY.sprint_key != SPRINT_KEY:")
	require.NotEqual(t, -1, invalidKeyEnd, "workflow must validate sprint identity after the selected entity key")
	requireF12Ordered(t, workflow[invalidKeyStart:invalidKeyStart+invalidKeyEnd], path,
		"if SELECTED_ENTITY.key is missing, is not a string, empty, or whitespace-only:",
		"report the selected entity key is invalid",
		`LOOP_OUTCOME = "paused"`,
		"break")
}

func TestB081RunSprintSummaryDoesNotClaimCompletionWithoutProof(t *testing.T) {
	path := "internal/sharkdata/default_data/skills/sprint-execution/workflows/run-sprint.md"
	workflow := readF12Authored(t, path)

	requireF12Contains(t, workflow, path,
		"[Sprint {SPRINT_KEY}] Pull-loop paused; the sprint was not verified drained.",
		"No dispatchable entity was selected; sprint drain was not verified.")
	requireF12Excludes(t, workflow, path, "[Sprint {SPRINT_KEY}] Pull-loop complete.")
}

func TestB081RunSprintSkillsAndPromptUseScopedSelector(t *testing.T) {
	for _, path := range []string{
		"internal/sharkdata/default_data/skills/sprint-execution/SKILL.md",
	} {
		requireF12Contains(t, readF12Authored(t, path), path, "shark plan S### --json")
	}

	promptPath := "internal/sharkdata/default_data/prompts/sprint/active.md"
	requireF12Contains(t, readF12Authored(t, promptPath), promptPath, "shark plan {{.id}} --json")
	verbPath := "skills/shark-rider/verbs/run-sprint.md"
	requireF12Contains(t, readF12Authored(t, verbPath), verbPath, "shark plan S###")
	riderPath := "skills/shark-rider/SKILL.md"
	requireF12Contains(t, readF12Authored(t, riderPath), riderPath, "`shark plan S###` → `/shark-rider run` per entity")
}

func TestB081RunSprintCLIReferenceUsesKeylessSyntax(t *testing.T) {
	path := "docs/cli-reference/sprint-commands.md"
	cliReference := readF12Authored(t, path)
	requireF12Excludes(t, cliReference, path, "shark sprint next [sprint-key]", "shark sprint next S024")
	requireF12Contains(t, cliReference, path, "shark sprint next [flags]")
}
