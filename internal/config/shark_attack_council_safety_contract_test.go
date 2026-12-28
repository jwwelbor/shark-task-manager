package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// These tests pin the safety rules and cross-document invariants added in
// CC-059 round 2 rework (R2-B1, R2-N1..R2-N10, N13..N15, N18).

func TestCouncil_ClientHoldAndProvisionalSafetyRules(t *testing.T) {
	escalation := readCouncilFile(t, "context", "client-escalation.md")
	test := flat(section(t, escalation, "## The test"))
	assertInOrder(t, test,
		"Whatever it says, an outcome that can't be undone or overturns a ruling marked `client` still goes to the client.",
		"With no `docs/product/escalation_triggers.md`, a ruling goes to the client when its outcome would:",
		"overturn a ruling marked `client`.",
		"The roster's `escalation.route` field is required by the roster validator",
	)

	hold := flat(section(t, escalation, "### Hold for the client"))
	assertContainsAll(t, hold, "hold safety", []string{
		"Run these one at a time, and stop at the first failure.",
		"Supersede the council Question only after `blocking-for` lists the client Question on every waiting item",
	})

	provisional := flat(section(t, escalation, "### Rule provisionally"))
	assertInOrder(t, provisional,
		"**Pre-ruling open, hold, and verify steps:** First open and configure the client Question",
		"stop there.",
		"**Only after those steps complete:** Then record the ruling as provisional",
		"For work inside provisional scope, nothing holds the work, so keep every claim.",
	)

	step8 := flat(section(t, readCouncilFile(t, "workflows", "deliberate.md"), "## 8. Pass it to the builders, then release the work"))
	assertContainsAll(t, step8, "step 8 failure stop", []string{
		"If any change in 1 or 2 fails, do not respond on the Question. Report the failure and keep the hold until the change is made.",
	})
}

func TestCouncil_WalkthroughHandsOffClientQuestionsOutsideBoundaries(t *testing.T) {
	root := findRepoRootForAudit(t)
	verb := flat(readContractFile(t, root, "skills", "shark-rider", "verbs", "walkthrough.md"))
	assertContainsAll(t, verb, "walkthrough verb hand-off", []string{
		"A Question whose `current_responder` is `client` is not answered here.",
		"ends the walk for that Question and runs outside the walk's boundaries",
	})

	skill := flat(readContractFile(t, root, "internal", "sharkdata", "default_data", "skills", "solution-walkthrough", "SKILL.md"))
	assertContainsAll(t, skill, "solution-walkthrough hand-off", []string{
		"A Question whose `current_responder` is `client` is never answered in the walk",
		"ends the walk for that Question and runs outside the walk's boundaries",
	})
}

func TestCouncil_SprintWorkflowsAndParallelTeamStayAligned(t *testing.T) {
	root := findRepoRootForAudit(t)
	runTeam := flat(readContractFile(t, root, "internal", "sharkdata", "default_data", "skills", "sprint-execution", "workflows", "run-sprint-team.md"))
	assertContainsAll(t, runTeam, "run-sprint-team split bullets", []string{
		"- If its status is `planning` and a council ruling in force names its start",
		"If the start fails, print the error and stop.",
		"- If its status is `planning` and no council ruling in force names its start",
		"no team run was started.",
	})

	planSprint := flat(readContractFile(t, root, "internal", "sharkdata", "default_data", "skills", "sprint-planning", "workflows", "plan-sprint.md"))
	assertInOrder(t, planSprint,
		"## Step 1.5: Tech-Debt Landmine Cross-Check",
		"docs/product/direction.md",
		"check whether open tech-debt",
		"Pull {TD-KEY} into this sprint now",
	)
	assertContainsAll(t, planSprint, "plan-sprint ruled add accounting", []string{
		"Remove any ruled items added in Step 3 (after the Step 2 `shark sprint plan` read) from `PLAN.backlog` before greedy fill so they cannot be selected twice.",
		"starting ONLY with ruled items added in Step 3 AFTER the Step 2 `shark sprint plan` read (items assigned before Step 2 are already deducted by Shark, and Step 1.5 tech-debt has no `agent_type`).",
		"count all session-added ruled items (Step 1.5 + Step 3) once against `--max-add=N`",
		"if ruled items were already added in Step 1.5 or Step 3",
		"starts the sprint automatically if it is still in planning status",
	})

	parallel := flat(readCouncilFile(t, "workflows", "parallel-team.md"))
	assert.NotContains(t, parallel, "auto-advances its parent", "parallel-team.md must not claim keyed shark plan writes")
	assertContainsAll(t, parallel, "parallel-team preview wording", []string{
		"parent whose direct children are all terminal only previews parent completion and selects no child work",
	})

	riderSkill := flat(readContractFile(t, root, "skills", "shark-rider", "SKILL.md"))
	assertContainsAll(t, riderSkill, "Rider sprint-authority pointers", []string{
		"shark-attack`'s `workflows/council.md` \"Sprint authority\"",
	})
}

func TestCouncil_LifecycleHtmlMentionsRuledSprintAdd(t *testing.T) {
	root := findRepoRootForAudit(t)
	html := flat(readContractFile(t, root, "docs", "workflow", "lifecycle-visual-reference.html"))
	assertContainsAll(t, html, "lifecycle HTML planning and active gates", []string{
		"or a council ruling that names the sprint and specific items",
		"Explicit confirmation before start (except <code>/run-sprint</code> auto-starting a planning sprint) and close, or a council ruling that names the sprint",
	})
}

// Sweeps every provisional-claim, hold-before-answer, and hold-handoff sibling
// site (CC-060 round 1 review N2, N3, N4) so no sibling regresses independently.
func TestCouncil_SweptProvisionalHoldAndHandoffSites(t *testing.T) {
	deliberate := readCouncilFile(t, "workflows", "deliberate.md")
	step6 := flat(section(t, deliberate, "## 6. Join once"))
	assertContainsAll(t, step6, "deliberate step 6 provisional hold-before-answer", []string{
		"open, hold, and verify steps in \"Rule provisionally\"",
		"`context/client-escalation.md`",
		"hold every out-of-scope item `<council-Q>` blocks via step 1 `(d)`",
		"`shark question blocking-for <entity-key> --json` lists `<client-Q>` before steps 7 and 8 / answering `<council-Q>`",
		"stop without answering `<council-Q>`",
	})
	assert.NotContains(t, step6, "Complete \"Rule provisionally\"", "step 6 must not refer circularly to the whole Rule provisionally section")
	step8 := flat(section(t, deliberate, "## 8. Pass it to the builders, then release the work"))
	assertInOrder(t, step8,
		"open, hold, and verify steps in \"Rule provisionally\"",
		"every out-of-scope item `<council-Q>` blocks is held",
		"`shark question blocking-for <entity-key> --json` lists `<client-Q>`",
		"stop without answering `<council-Q>`",
		"shark question respond Q###",
	)

	assertProvisionalClaimScoped(t)
	assertHoldHandoffSingleSourced(t)
}

func assertProvisionalClaimScoped(t *testing.T) {
	t.Helper()
	root := findRepoRootForAudit(t)
	for _, tc := range []struct {
		name string
		body string
		want string
		bad  string
	}{
		{"authority.md", readCouncilFile(t, "context", "authority.md"), "inside provisional scope under a provisional ruling", "Under a provisional ruling nothing holds the work:"},
		{"client-escalation.md", readCouncilFile(t, "context", "client-escalation.md"), "For work inside provisional scope, nothing holds the work, so keep every claim.", "Nothing holds the work, so keep every claim."},
		{"parallel-team.md", readCouncilFile(t, "workflows", "parallel-team.md"), "For work inside provisional scope under a provisional ruling, it keeps the claim", "Under a provisional ruling it keeps the claim"},
		{"council.md", readCouncilFile(t, "workflows", "council.md"), "for work inside provisional scope under a provisional ruling, the claim stays", "under a provisional ruling the claim stays"},
		{"shark-rider/verbs/run.md", readContractFile(t, root, "skills", "shark-rider", "verbs", "run.md"), "For work inside provisional scope under a provisional ruling, keep the claim", "Under a provisional ruling, keep the claim"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := flat(tc.body)
			assert.Containsf(t, text, tc.want, "%s must scope claim-keeping to provisional scope", tc.name)
			assert.NotContainsf(t, text, tc.bad, "%s must not keep an unscoped provisional claim sentence", tc.name)
		})
	}
}

func assertHoldHandoffSingleSourced(t *testing.T) {
	t.Helper()
	root := findRepoRootForAudit(t)
	resume := readCouncilFile(t, "workflows", "resume.md")
	handoff := flat(section(t, resume, "### Handoff content"))
	assertContainsAll(t, handoff, "resume.md hold handoff definition", []string{
		"The answer-replacement handoff built in step 2 carries only:",
		"For any **Question hold** (routine, council, or client), record these four **Question-hold fields** on the held entity as a blocker note before releasing the claim: - the held entity's key - the Question key (`<Q###>`, or `<client-Q>` for a client hold) - the Question's status (and summary) - evidence pointers Record only these four Question-hold fields; never include rendered prompt content, credentials, access tokens, or transcripts.",
		"shark notes add <entity-key> --type blocker",
		"`handoff` is not a valid note type",
		"Pass free text in single quotes",
		"`workflows/deliberate.md` step 2",
	})
	assert.NotContains(t, handoff, "those same four fields", "Question-hold blocker note must list its own four fields")

	deadline := flat(section(t, resume, "### Deadline stop"))
	assertContainsAll(t, deadline, "resume.md deadline stop", []string{
		"four **Question-hold fields**",
		"never rendered prompts, credentials, access tokens, or transcripts",
		"satisfies both step 2 and step 3",
	})
	parallelHold := flat(section(t, readCouncilFile(t, "workflows", "parallel-team.md"), "## Question holds and council routing"))
	assert.Contains(t, parallelHold, "recording only the four Question-hold fields")

	restore := flat(section(t, resume, "## Restore durable context (worker refresh)"))
	assertContainsAll(t, restore, "resume.md restore context", []string{
		"`--type blocker` notes",
		"Question-hold handoff",
		"shark <epic|feature|task|bug|change|td> notes <entity-key> --type blocker",
	})
	assertHoldHandoffPointers(t, root, resume)
}

func assertHoldHandoffPointers(t *testing.T, root, resume string) {
	t.Helper()
	for _, tc := range []struct {
		name    string
		body    string
		heading string
		count   int
	}{
		{"client-escalation.md", readCouncilFile(t, "context", "client-escalation.md"), "### Hold for the client", 1},
		{"deliberate.md", readCouncilFile(t, "workflows", "deliberate.md"), "## 1. Look for an earlier ruling", 2},
		{"parallel-team.md", readCouncilFile(t, "workflows", "parallel-team.md"), "## Question holds and council routing", 3},
		{"authority.md", readCouncilFile(t, "context", "authority.md"), "## During a live consultation the parent MUST", 1},
		{"shark-rider/verbs/run.md", readContractFile(t, root, "skills", "shark-rider", "verbs", "run.md"), "### `spawn_agent`", 1},
		{"resume.md#Deadline_stop", resume, "### Deadline stop", 1},
	} {
		t.Run("handoff_pointer/"+tc.name, func(t *testing.T) {
			sec := flat(section(t, tc.body, tc.heading))
			assert.Containsf(t, sec, "`workflows/resume.md`", "%s must cite workflows/resume.md", tc.name)
			assert.Containsf(t, sec, "### Handoff content", "%s must cite ### Handoff content", tc.name)
			assert.Equalf(t, tc.count, strings.Count(sec, "### Handoff content"), "%s hold-handoff pointer count mismatch", tc.name)
		})
	}
}

// Several sprints can be active, so a client hold on one sprint's last item
// must not stall the council, and the way past it keeps the sprint authority.
func TestCouncil_HeldSprintWorkDoesNotStallTheNextSprint(t *testing.T) {
	authority := flat(section(t, readCouncilFile(t, "workflows", "council.md"), "## Sprint authority"))
	assertContainsAll(t, authority, "held sprint work", []string{
		"Several sprints can be active at once",
		"Each still needs the ruling described above",
		"If the sprint goal isn't met without the held item, reject the review and leave the sprint open",
		"`--carryover=next` moves unfinished items to a `planning` sprint, never to one already active",
		"`/shark-rider run <key>`",
		"An item can be assigned to only one sprint at a time",
		"`shark plan <S###> --json`",
		"`shark sprint add` rejects idea keys",
		"`shark idea convert task <idea-key> --epic=<E##> --feature=<E##-F##>`",
	})

	hold := flat(section(t, readCouncilFile(t, "context", "client-escalation.md"), "### Hold for the client"))
	assert.Contains(t, hold, "`workflows/council.md` \"Sprint authority\"")
}
