package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests protect the behavior the owner asked for in CC-059: the council
// rules on questions instead of parking them, asks the client only about
// outcomes that matter, and leaves a ruling that every later turn finds.

func readCouncilFile(t *testing.T, parts ...string) string {
	t.Helper()
	base := []string{"internal", "sharkdata", "default_data", "skills", "shark-attack"}
	return readContractFile(t, findRepoRootForAudit(t), append(base, parts...)...)
}

// flat collapses line wrapping so a reflowed paragraph doesn't fail a test
// that is about its meaning.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

// assertInOrder fails when any needle is missing or appears before the one
// listed ahead of it.
func assertInOrder(t *testing.T, contents string, needles ...string) {
	t.Helper()
	at := 0
	for _, needle := range needles {
		i := strings.Index(contents[at:], needle)
		require.NotEqualf(t, -1, i, "%q is missing or out of order", needle)
		at += i + len(needle)
	}
}

func section(t *testing.T, contents, heading string) string {
	t.Helper()
	start := strings.Index(contents, heading+"\n")
	require.NotEqualf(t, -1, start, "missing section %q", heading)
	rest := contents[start+len(heading):]
	level := heading[:strings.Index(heading, " ")+1]
	if end := strings.Index(rest, "\n"+level); end != -1 {
		return rest[:end]
	}
	return rest
}

func TestCouncil_MaterialQuestionEndsInARuling(t *testing.T) {
	route := section(t, readCouncilFile(t, "workflows", "council.md"), "## Route a material question")

	assert.Contains(t, route, "`deliberate.md`")
	assert.NotContains(t, route, "status: unresolved")
	assert.NotContains(t, route, "pause/review")
	assert.Contains(t, flat(route), "A material question ends in a ruling, or in a Question for the client")
	assert.NotContains(t, readCouncilFile(t, "workflows", "parallel-team.md"), "Do not\n  mint or claim a `Q###`",
		"team runs must use the same council Question as solo runs")
}

func TestCouncil_EarlierRulingIsCheckedBeforeSeatsAreLaunched(t *testing.T) {
	assertInOrder(t, readCouncilFile(t, "workflows", "deliberate.md"),
		"## 1. Look for an earlier ruling", "`docs/product/direction.md`", "Launch no seats",
		"## 2. Open the Question", "## 5. Get the answers, separately")
}

// The gate opens when the last response is recorded, so a builder could start
// on stale state if the response came before the ruling or the Shark updates.
func TestCouncil_AnswerIsRecordedAfterRulingAndSharkUpdates(t *testing.T) {
	body := readCouncilFile(t, "workflows", "deliberate.md")
	assertInOrder(t, body, "## 7. Record the ruling", "## 8. Pass it to the builders",
		"`workflows/align-plan.md`", "--type decision",
		"shark claim Q### --by=council", "shark question respond Q###",
		"shark question resolve Q###", "shark release Q###")
	assert.Equal(t, 1, strings.Count(body, "shark question respond"),
		"no earlier step may record the answer")
}

func TestCouncil_ClientEscalationIsAboutTheOutcome(t *testing.T) {
	body := readCouncilFile(t, "context", "client-escalation.md")
	test := flat(section(t, body, "## The test"))
	assertContainsAll(t, test, "client escalation test", []string{
		"docs/product/escalation_triggers.md",
		"change the vision, the success criteria or the target persona",
		"spend beyond a budget the client already approved, or add a new recurring cost",
		"platform or vendor that is hard to leave",
		"impossible to undo",
		"overturn a ruling marked `client`",
		"These are **not** reasons to ask the client: the seats disagree",
	})

	waiting := flat(section(t, body, "## What happens while the client decides"))
	assertContainsAll(t, waiting, "waiting rules", []string{
		"| No rush, or undoing it would be large or complicated | Hold for the client |",
		"| A deadline or real urgency, and easy to undo | Rule provisionally |",
		"| Urgent, but undoing it would be large or complicated | Hold for the client, and mark the request urgent |",
		"Never rule provisionally on spending that isn't approved",
	})
}

// Superseding first, or linking before configuring, leaves a moment with no
// qualifying gate.
func TestCouncil_ClientHoldNeverOpensTheGate(t *testing.T) {
	hold := section(t, readCouncilFile(t, "context", "client-escalation.md"), "### Hold for the client")
	assertInOrder(t, hold, "shark question create", "--blocking",
		"configure-workflow <client-Q>", "shark link <client-Q>", "shark question supersede <council-Q>")
	assert.Contains(t, flat(hold), "Never record a `council` answer on the first Question")
}

func TestCouncil_NoAgentAnswersAsTheClient(t *testing.T) {
	assert.Contains(t, readCouncilFile(t, "context", "client-escalation.md"), "**No agent answers as the client.**")
	assert.Contains(t, readCouncilFile(t, "context", "council-seats.md"), "Never seat the `client` persona")
	assert.Contains(t, flat(readCouncilFile(t, "workflows", "route-question.md")), "Never dispatch an agent for it")

	run := readContractFile(t, findRepoRootForAudit(t), "skills", "shark-rider", "verbs", "run.md")
	assertInOrder(t, run, "### `spawn_agent`", "`client`: do not claim and do not spawn",
		"`council`: follow `shark-attack`'s `workflows/deliberate.md`", "**Branch A")
}

func TestCouncil_SeatsAnswerIndependently(t *testing.T) {
	deliberate := flat(readCouncilFile(t, "workflows", "deliberate.md"))
	assertContainsAll(t, deliberate, "independence rules", []string{
		"Launch every seat at the same time as its own host subagent, read-only",
		"Don't show a seat another seat's answer",
		"Keep the brief neutral",
		"Is this needed now, next, later or never?",
		"Don't count votes",
	})
	seats := readCouncilFile(t, "context", "council-seats.md")
	assertContainsAll(t, seats, "seat sources", []string{
		"`docs/personas/`", "D01 vision", "D02 success criteria",
		"`product-manager`, `cx-designer`, `architect`, `tech-director`",
	})
	assert.Contains(t, readCouncilFile(t, "context", "roster-schema.yaml"), "persona: cx-designer")
}

func TestCouncil_KeepsSharkPlanInLineWithDirection(t *testing.T) {
	align := flat(readCouncilFile(t, "workflows", "align-plan.md"))
	assertContainsAll(t, align, "plan alignment", []string{
		"`docs/product/direction.md`",
		"Unfinished `depends_on` and `blocks` links; then `follows` links; then priority",
		"Business value and the wording of a ruling don't change the ranking",
		"Change only what a client or council ruling supports",
		"Run `shark plan --json` again",
	})
	assert.Contains(t, readCouncilFile(t, "workflows", "whats-next.md"), "## Check that `shark plan` agrees")
}

func TestCouncil_WhatsNextIsGenericAndNeverDispatches(t *testing.T) {
	body := readCouncilFile(t, "workflows", "whats-next.md")
	assert.Contains(t, body, "Never use `shark next`")
	assert.NotRegexp(t, regexp.MustCompile(`(?m)^\s*shark next`), body)
	assert.NotRegexp(t, regexp.MustCompile("(?i)wwgm|wormwood"), body)
	assertInOrder(t, section(t, body, "## Reconcile before recommending"),
		"Client rulings", "Council rulings", "critical path", "live Shark state", "roadmap")
}

func TestCouncil_SprintAuthorityNeedsANamedSprintAndAGoalReview(t *testing.T) {
	authority := flat(section(t, readCouncilFile(t, "workflows", "council.md"), "## Sprint authority"))
	assertContainsAll(t, authority, "sprint authority", []string{
		"**names that sprint**",
		"an accepted sprint goal review exists",
		"Nobody who built the work accepts it",
		"Without a ruling, those workflows ask the owner as before",
	})

	// No file may keep the old rule, or two procedures would disagree about
	// who can start or close a sprint.
	root := findRepoRootForAudit(t)
	ownerOnly := regexp.MustCompile(`(?i)only the owner (may )?(starts?|closes?)|owner alone (starts?|closes?)|owner-only close|starting is an explicit user action`)
	for _, dir := range []string{
		filepath.Join(root, "skills", "shark-rider"),
		filepath.Join(root, "internal", "sharkdata", "default_data"),
	} {
		require.NoError(t, filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".md") {
				return err
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			assert.Emptyf(t, ownerOnly.FindString(flat(string(contents))), "%s keeps the owner-only sprint rule", path)
			return nil
		}))
	}
}

func TestCouncil_BuildersLookUpStandingDirection(t *testing.T) {
	root := findRepoRootForAudit(t)
	prompts := filepath.Join("internal", "sharkdata", "default_data", "prompts")
	guard := readContractFile(t, root, prompts, "_partials", "_product_critical_path_guard.md")
	assert.Contains(t, guard, "docs/product/direction.md")
	assert.Contains(t, guard, "Do not decide the matter again")

	const invocation = `{{template "_product_critical_path_guard" .}}`
	for _, prompt := range []string{
		"sprint/planning.md", "sprint/active.md", "sprint/closing.md",
		"epic/assessment.md", "epic/refinement.md", "epic/design.md", "epic/decomposition.md", "epic/active.md",
		"feature/specification.md", "feature/test_planning.md", "feature/task_generation.md",
		"feature/task_review.md", "feature/approval.md", "task/development.md",
	} {
		body := readContractFile(t, root, prompts, filepath.FromSlash(prompt))
		assert.Truef(t, strings.Contains(body, invocation) || strings.Contains(body, "docs/product/direction.md"),
			"%s must look up the standing direction", prompt)
	}
}

func TestCouncil_RequestsReachTheProcedure(t *testing.T) {
	root := findRepoRootForAudit(t)
	for _, skill := range []string{
		readContractFile(t, root, "skills", "shark-attack", "SKILL.md"),
		readCouncilFile(t, "SKILL.md"),
	} {
		assertContainsAll(t, skill, "council entry point", []string{
			"product direction, roadmap, feature priority, architecture approach, issues and open questions",
			"what should we do next", "workflows/deliberate.md", "workflows/whats-next.md",
		})
	}

	query := readContractFile(t, root, "skills", "shark-rider", "verbs", "query.md")
	assertInOrder(t, query, "## Council-intent recognizer", "workflows/deliberate.md",
		"bundle is older than this skill", "## Consult-intent recognizer")
}

// The council's commands and pointer rules are checked against the CLI, so a
// worker that copies them verbatim isn't refused.
func TestCouncil_RecordingCommandsMatchTheCLI(t *testing.T) {
	deliberate := flat(readCouncilFile(t, "workflows", "deliberate.md"))
	assertContainsAll(t, deliberate, "resolution pointers", []string{
		"| `product_decision` | `docs/product/progress.md#<anchor>`, always, even when the full record sits in another file",
		"| `architecture_decision` | `<adr-path>;<affected-doc-path>`: two or more existing repo-relative files separated by semicolons, with no `#anchor`",
		"| `feature_change` | The entity's existing doc path, with no `#anchor`",
		`shark related-docs add "<ruling ID>" <record-file-path> --<epic|feature|task|bug|change|tech-debt>=<key>`,
		"one entity per call",
		"without an `#anchor`",
		"A sprint ruling gets only the decision note",
	})
	assert.NotContains(t, deliberate, "the pointer is a path in the project")

	escalation := flat(section(t, readCouncilFile(t, "context", "client-escalation.md"), "## The client's answer"))
	assertContainsAll(t, escalation, "client answer flags", []string{
		"--by=client", "--responder=client", "--resolution-owner=client",
		"Superseding the council Question keeps `--resolution-owner=tech-director`",
	})

	// A trailing backslash continues the goal-review command onto its next line.
	authority := strings.ReplaceAll(flat(section(t, readCouncilFile(t, "workflows", "council.md"), "## Sprint authority")), ` \ `, " ")
	assertContainsAll(t, authority, "sprint commands", []string{
		"shark sprint start <S###> --json",
		"shark sprint goal-review <S###> --goal=... --before=... --after=... --reviewer=product-manager --outcome=accepted --json",
		"shark sprint close <S###> [--carryover=next|backlog] --json",
		"`skills/sprint-execution/workflows/run-sprint.md`",
		"`close` is refused unless the latest goal review is accepted",
	})

	align := flat(readCouncilFile(t, "workflows", "align-plan.md"))
	assertContainsAll(t, align, "plan alignment commands", []string{
		"`shark unlink <later> <earlier> --type=<type>`",
		"An open blocking Question holds an item only in `shark plan <sprint>`, in standalone collection plans (bugs, change cards, tech debt) and in `shark next <key>`. It does **not** hold the item in bare `shark plan` or `shark plan <epic|feature>`",
		"A draft epic or feature has no `on_hold` transition",
		"`follows` links (epics) or `--order` (features, tasks)",
		`shark status set <key> on_hold --reason="<ruling ID>: ..."`,
	})
}
