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
	team := flat(readCouncilFile(t, "workflows", "parallel-team.md"))
	assert.NotContains(t, team, "Do not mint or claim a `Q###`", "team runs must use the same council Question as solo runs")
	assert.Contains(t, team, "the coordinator runs `council.md`, which opens one `Q###` for the council and rules")
}

// Both provisional paths must hold and verify every out-of-scope item blocked
// by <council-Q> before recording an answer on <council-Q>.
func TestCouncil_ProvisionalPathsHoldOutOfScopeBeforeAnswering(t *testing.T) {
	earlier := flat(section(t, readCouncilFile(t, "workflows", "deliberate.md"), "## 1. Look for an earlier ruling"))
	assertInOrder(t, earlier,
		"**Provisional:** apply `(d)` to every item `<council-Q>` blocks that is outside provisional scope",
		"`shark question blocking-for <entity-key> --json` lists `<client-Q>` BEFORE recording the answer on `<council-Q>`",
		"If any `(d)` check or command fails, do NOT answer `<council-Q>`",
		"record the answer on `<council-Q>` per step 8",
	)

	provisional := flat(section(t, readCouncilFile(t, "context", "client-escalation.md"), "### Rule provisionally"))
	assertInOrder(t, provisional,
		"Apply `workflows/deliberate.md` step 1 `(d)` to every item `<council-Q>` blocks that is outside provisional scope",
		"`shark question blocking-for <entity-key> --json` lists `<client-Q>` BEFORE recording the answer on `<council-Q>`",
		"If any `(d)` check or command fails, do NOT answer `<council-Q>`",
		"Then record the ruling as provisional",
		"answer the council's Question",
		"For work inside provisional scope, nothing holds the work, so keep every claim.",
	)

	authority := flat(readCouncilFile(t, "context", "authority.md"))
	assert.Contains(t, authority, "For work inside provisional scope under a provisional ruling, nothing holds the work")
	assert.NotContains(t, authority, "Under a provisional ruling nothing holds the work:")
}

// A Question that waits for the client is the client's alone. If the council
// replaced or answered it, held work would be released without the client.
func TestCouncil_ClientQuestionIsNeverAnsweredOrReplacedByTheCouncil(t *testing.T) {
	deliberate := readCouncilFile(t, "workflows", "deliberate.md")
	earlier := flat(section(t, deliberate, "## 1. Look for an earlier ruling"))
	assertInOrder(t, earlier,
		"**(a) Invariant:** While `<client-Q>` (`current_responder == client`, `open` or `answering`) is pending, never answer, replace, or supersede `<client-Q>`, launch no seats, and release no claim on a waiting item until `shark question blocking-for <entity-key> --json` lists `<client-Q>` for that item.",
		"**(b) Resume any interrupted `<council-Q>` first:** If an unanswered `council` Question for the same matter still sits beside `<client-Q>`",
		"do NOT test `--blocking` on `<client-Q>`, because a hold with nothing waiting is also non-blocking",
		"ONLY AFTER `blocking-for` lists `<client-Q>` on every one of them, supersede `<council-Q>`",
		"**(c) In-scope provisional delivery:** An item is covered ONLY when a `docs/product/direction.md` row marked `provisional (<client-Q>)` exists and the item stays within provisional scope",
		"**(d) Hold every other waiting item (with or without a provisional ruling in force):** For every other item that cannot safely continue without the client's answer — including an item outside a provisional ruling's scope:",
		"Check `shark question blocking-for <entity-key> --json`; if `<client-Q>` already blocks it, do not re-link",
		"no unintended pre-existing `question_blocks` edges would be activated, then run `shark question update <client-Q> --blocking`",
		"shark link <client-Q> <entity-key> --type=question_blocks",
		"Never deliver a provisional ruling or fall through to the standing-ruling bullet for an unheld waiting item.",
		"**(e) Always report and stop:** In every case under this pending-`<client-Q>` bullet",
		"report either the provisional ruling delivered or that the matter waits for the client, name `<client-Q>`, and stop.",
	)
	open := flat(section(t, deliberate, "## 2. Open the Question"))
	assertContainsAll(t, open, "step 2", []string{
		"One whose current responder is `client` is never reused, replaced or superseded (except linking or marking `--blocking` as step 1 describes): stop as step 1 says",
	})
	assertInOrder(t, flat(deliberate), "has current responder `client`", "never answer, replace, or supersede `<client-Q>`", "## 2. Open the Question")

	clientAnswer := flat(section(t, readCouncilFile(t, "context", "client-escalation.md"), "## The client's answer"))
	assertContainsAll(t, clientAnswer, "leftover council cleanup", []string{
		"blocking-for",
		"shark question open-by-responder council --json",
		"any leftover unsuperseded `council` Question that asks this same matter",
		"--resolution-owner=tech-director --superseded-by=<client-Q> --reason='Meets the client-escalation test: <line>'",
	})
}

// Archiving ends a sprint for good, so a council ruling may start or close an
// active sprint through the sprint commands and nothing more.
func TestCouncil_RulingNeverStandsInForTheUserAtArchive(t *testing.T) {
	root := findRepoRootForAudit(t)
	closing := flat(readContractFile(t, root, "internal", "sharkdata", "default_data", "prompts", "sprint", "closing.md"))
	assert.Contains(t, closing, "Archiving is gated on explicit user confirmation — release outcome `pass` only after the retro is confirmed")
	assert.NotContains(t, closing, "council", "the closing prompt must leave archive to the user")

	authority := flat(section(t, readCouncilFile(t, "workflows", "council.md"), "## Sprint authority"))
	assertContainsAll(t, authority, "archive limit", []string{
		"A ruling never archives a sprint, and never releases `pass` from the `closing` step",
		"still needs the user's explicit confirmation and a confirmed retro",
	})
}

func TestCouncil_EarlierRulingIsCheckedBeforeSeatsAreLaunched(t *testing.T) {
	deliberate := readCouncilFile(t, "workflows", "deliberate.md")
	earlier := flat(section(t, deliberate, "## 1. Look for an earlier ruling"))
	assertContainsAll(t, earlier, "standing-ruling bullet", []string{
		"If a standing ruling covers the question and its \"Reopens when\" condition isn't met, answer from it, name its ID, and stop. Launch no seats.",
	})
	assertInOrder(t, deliberate,
		"## 1. Look for an earlier ruling", "`docs/product/direction.md`", "Launch no seats.",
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
		"A declined or deferred proposal that adds no cost or commitment does not escalate solely because the rejected option carried a cost.",
		"or drop something that was promised",
		"or have legal, privacy, security or public-release consequences",
		"These are **not** reasons to ask the client: the seats disagree",
	})

	waiting := flat(section(t, body, "## What happens while the client decides"))
	assertContainsAll(t, waiting, "waiting rules", []string{
		"| No rush, or undoing it would be large or complicated | Hold for the client |",
		"| A deadline or real urgency, and easy to undo | Rule provisionally |",
		"| Urgent, but undoing it would be large or complicated | Hold for the client, and mark the request urgent |",
		"Never rule provisionally on spending that isn't approved, or on a step that can't be undone",
		"An outcome that overturns a ruling marked `client` is never provisional either",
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
		"Run the matching view again",
	})
	// Bare `shark plan` ranks epics only, so a sprint, standalone or hold
	// ruling can never show there (B136).
	assertContainsAll(t, align, "view matched to the ruling", []string{
		"## Match the view to the ruling",
		"Bare `shark plan` ranks epics only",
		"`shark plan <sprint-key> --json` or `shark plan sprint --json`",
		"`shark plan bugs --json`, `shark plan change-cards --json` or `shark plan tech-debt --json`",
		"`shark question blocking-for <entity-key> --json`",
		"`shark plan <epic-key> --json`",
	})
	deliberate := flat(readCouncilFile(t, "workflows", "deliberate.md"))
	assert.Contains(t, deliberate, "until the view that matches the ruling offers what the ruling puts first")
	assert.NotContains(t, deliberate, "until `shark plan` offers what the ruling puts first")
	// Sprint and collection views omit held items, and the hold ends only
	// after step 8.1: waiting for a held item to appear would never finish.
	assert.Contains(t, align, "leaves out only because an open blocking Question holds it is aligned")
	assert.Contains(t, deliberate, "left out only because `<council-Q>` still blocks it counts as aligned")
	// The ruling's own Question hold ends with the answer, so it cannot carry
	// out a ruling to hold the item.
	assert.Contains(t, align, "A ruling to hold or defer an item is met only by something that outlasts the answer")
	assert.Contains(t, align, "The ruling's own Question is not such a hold")
	assert.Contains(t, flat(readCouncilFile(t, "workflows", "whats-next.md")), "Every `shark plan` form is read-only")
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
		"**Add:** the ruling names the sprint and the specific items to add",
		"an accepted sprint goal review exists",
		"Nobody who built the work accepts it",
		"Without a ruling, those workflows ask the owner as before",
	})

	root := findRepoRootForAudit(t)
	sprintDocs := flat(readContractFile(t, root, "docs", "cli-reference", "sprint-commands.md"))
	assertContainsAll(t, sprintDocs, "sprint-commands.md corrected sentences", []string{
		"Or run `/run-sprint`, which starts a planning sprint automatically.",
		"5. **Asks before closing** — never auto-closes, unless a council ruling that names the sprint's close is in force",
		"It reports terminal or paused work and **asks the owner before closing**. A council ruling that names the sprint's close stands in for the owner; without one it never closes a sprint automatically.",
		"only under a council ruling that names its start, and never revives a closed one.",
		"Both `/run-sprint` and `/run-sprint-team` prompt you to close at the end, unless a council ruling that names the sprint's close is in force.",
		"Only `shark sprint start`, `/run-sprint`, or a council ruling that names the sprint starts one",
		"**No auto-close.** Both execution skills prompt before calling `shark sprint close`, unless a council ruling names the sprint's close and an accepted goal review exists.",
		"except `/run-sprint` auto-starting a `planning` sprint. A council ruling that names the sprint can stand in for it on `sprint add` (for items the ruling names), `sprint start` and `sprint close`, never on `sprint archive`",
	})

	// No file may keep the old rule, or two procedures would disagree about
	// who can start or close a sprint.
	ownerOnly := regexp.MustCompile(`(?i)only the owner (may )?(starts?|closes?)|owner alone (starts?|closes?)|owner-only close|` +
		`starting( a sprint)? is (always )?an explicit user (action|step)|owner retains the sprint close gate|` +
		`never starts? or closes? (it|a sprint) automatically`)
	for _, dir := range []string{
		filepath.Join(root, "skills", "shark-rider"),
		filepath.Join(root, "skills", "shark-attack"),
		filepath.Join(root, "docs", "cli-reference"),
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

// These assertions pin the documented wording of the council's commands and
// pointer rules. That the commands and flags exist on the CLI is checked by
// TestCouncilProcedures_NameFlagsThatTheCLIAccepts in internal/cli/commands.
func TestCouncil_DocumentedCommandsAndPointerRules(t *testing.T) {
	deliberate := flat(readCouncilFile(t, "workflows", "deliberate.md"))
	// The pointer table lives in one place, question-management.
	questions := flat(readContractFile(t, findRepoRootForAudit(t), "internal", "sharkdata", "default_data", "skills", "question-management", "SKILL.md"))
	assertContainsAll(t, questions, "resolution pointers", []string{
		"| `product_decision` | Existing `docs/product/progress.md#<decision-anchor>`, always, even when the full record sits in another file",
		"| `architecture_decision` | Existing `<adr-path>;<affected-architecture-or-spec-path>`: two or more existing repo-relative files separated by semicolons, with no `#anchor`",
		"| `feature_change` | Existing authoritative feature specification or document path, with no `#anchor`",
	})
	assert.NotContains(t, deliberate, "| `architecture_decision` | `<adr-path>", "deliberate.md points at the one table instead of copying it")
	assertContainsAll(t, deliberate, "resolution pointers", []string{
		"as the table in `skills/question-management/SKILL.md` says",
		"a `product_decision` always points at `docs/product/progress.md#<anchor>`",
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
		"shark sprint add <S###> <KEY> --json",
		"shark sprint start <S###> --json",
		"shark sprint goal-review <S###> --goal=... --before=... --after=... --reviewer=product-manager --outcome=accepted --json",
		"shark sprint close <S###> [--carryover=next|backlog] --json",
		"`skills/sprint-planning/workflows/plan-sprint.md`",
		"`skills/sprint-execution/workflows/run-sprint.md`",
		"`close` is refused unless the latest goal review is accepted",
	})

	align := flat(readCouncilFile(t, "workflows", "align-plan.md"))
	assertContainsAll(t, align, "plan alignment commands", []string{
		"`shark unlink <later> <earlier> --type=<type>`",
		"An open blocking Question holds an item only in `shark plan <sprint>`, in standalone collection plans (bugs, change cards, tech debt) and in `shark next <key>`. It does **not** hold the item in bare `shark plan` or `shark plan <epic|feature>`",
		"A draft epic or feature has no `on_hold` transition",
		"`follows` links (epics) or `--order` (features, tasks)",
		`shark status set <key> on_hold --reason='<ruling ID>: ...'`,
	})
}

// CC-060 trial fixes: keep seats self-contained when bundled files are not on
// disk, prevent unnecessary client confirmations, and single-source the
// valid note type for client-hold handoffs in workflows/resume.md.
func TestCouncil_TrialFixesArePinned(t *testing.T) {
	seats := flat(readCouncilFile(t, "context", "council-seats.md"))
	assertContainsAll(t, seats, "CC-060 seat brief fixes", []string{
		"always include \"## The test\" from `shark skill get shark-attack context/client-escalation.md` in the brief or packet",
		"add `docs/product/escalation_triggers.md` when it exists",
		"never either/or",
		"never ask the client to confirm a council-level ruling",
	})

	hold := flat(section(t, readCouncilFile(t, "context", "client-escalation.md"), "### Hold for the client"))
	assert.NotContains(t, hold, "--type handoff")
}

// Each missing capability falls back on its own (B134, ruling
// R-2026-12-28-01). A blanket Sequential rule made both parallel topologies
// unreachable, because no documented host supports Interrupt.
func TestCouncil_ProviderFallbacksArePerCapability(t *testing.T) {
	dir := filepath.Join(findRepoRootForAudit(t), "internal", "sharkdata", "default_data", "skills", "shark-attack", "providers")
	providers, err := filepath.Glob(filepath.Join(dir, "*.md"))
	require.NoError(t, err)
	require.NotEmpty(t, providers)
	for _, path := range providers {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			fallback := section(t, readCouncilFile(t, "providers", name), "## Sequential Fallback")
			bullets := strings.Split(fallback, "\n- ")
			intro := flat(bullets[0])
			assert.Containsf(t, intro, "`Sequential` applies only when a parallel topology lacks its own evidence", "%s intro", name)
			assert.NotContainsf(t, intro, "Interrupt", "%s intro", name)
			assert.NotContainsf(t, intro, "MUST fall back", "%s intro", name)
			rules := map[string]string{}
			for _, bullet := range bullets[1:] {
				capability, rule, _ := strings.Cut(flat(bullet), ":")
				rules[capability] = rule
				if capability != "**Isolation**" && capability != "**Ownership scope**" {
					assert.NotContainsf(t, rule, "Sequential", "%s %s fallback", name, capability)
				}
			}
			assert.Containsf(t, rules["**Interrupt**"], "deadline-only", "%s Interrupt fallback", name)
			assert.Containsf(t, rules["**Follow-up**"], "bounded replacement", "%s follow-up fallback", name)
			assert.Containsf(t, rules["**Isolation**"], "only a `Parallel with isolation` request", "%s", name)
			assert.Containsf(t, rules["**Ownership scope**"], "only a `Parallel with ownership` request", "%s", name)
		})
	}
	codex := flat(section(t, readCouncilFile(t, "providers", "codex.md"), "## Sequential Fallback"))
	assert.Contains(t, codex, "`-C <DIR>` stays eligible for `Parallel with isolation`")
}

// A host with no provider file must not send the parent after a missing one,
// and a team run must say which capabilities it cannot do without (B134).
func TestCouncil_UnlistedHostAndTeamCapabilities(t *testing.T) {
	const unlisted = "A host with no `providers/<host>.md` file has undetected CLI capabilities"
	assert.Contains(t, flat(readCouncilFile(t, "SKILL.md")), unlisted)
	discovery := section(t, readCouncilFile(t, "workflows", "resume.md"), "## Capability discovery")
	assert.Contains(t, flat(discovery), unlisted)

	team := flat(readCouncilFile(t, "workflows", "parallel-team.md"))
	assertContainsAll(t, team, "team capability requirement", []string{
		"The required set is the ability to run concurrent workers plus evidence matching the requested topology",
		"Follow-up and interrupt are never required",
	})
}
