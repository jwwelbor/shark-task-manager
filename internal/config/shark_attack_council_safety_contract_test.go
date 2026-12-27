package config

import (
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
		"First open and configure the client Question",
		"Then record the ruling as provisional",
		"Nothing holds the work, so keep every claim.",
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
		"starting with any items already added under a ruling in this session",
		"count those already-added ruled items against `--max-add=N`",
		"if ruled items were already added in Step 1.5 or Step 3",
	})

	parallel := flat(readCouncilFile(t, "workflows", "parallel-team.md"))
	assertNotContains := []string{
		"auto-advances its parent",
	}
	for _, s := range assertNotContains {
		assert.NotContains(t, parallel, s, "parallel-team.md must not claim keyed shark plan writes")
	}
	assertContainsAll(t, parallel, "parallel-team preview wording", []string{
		"only previews parent completion and never writes",
	})

	riderSkill := flat(readContractFile(t, root, "skills", "shark-rider", "SKILL.md"))
	assertNotContainsSlash := "/shark-attack"
	assert.NotContains(t, riderSkill, assertNotContainsSlash, "Rider SKILL.md must not use leading-slash /shark-attack")
	assertContainsAll(t, riderSkill, "Rider sprint-authority pointers", []string{
		"shark-attack`'s `workflows/council.md` \"Sprint authority\"",
	})
}

func TestCouncil_LifecycleHtmlMentionsRuledSprintAdd(t *testing.T) {
	root := findRepoRootForAudit(t)
	html := flat(readContractFile(t, root, "docs", "workflow", "lifecycle-visual-reference.html"))
	assertContainsAll(t, html, "lifecycle HTML planning gate", []string{
		"or a council ruling that names the sprint and specific items",
	})
}
