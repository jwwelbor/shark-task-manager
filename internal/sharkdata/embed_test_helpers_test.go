package sharkdata

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// e34F02DemoScriptBundleWantForTest lists the substrings each embedded demo-script
// bundle file must contain, keyed by file role.
func e34F02DemoScriptBundleWantForTest() map[string][]string {
	return map[string][]string{
		"manifest": {
			"name: demo-script",
			"ownership: canonical",
		},
		"index": {
			"`demo-script`",
			"Portable, evidence-based demo scenario maps",
		},
		"skill": {
			"name: demo-script",
			"E34-interaction-map.md#i-01-readiness-evidence-shape",
			"TC-I-01-READINESS-SYMMETRY",
			"E34-F03",
			"E34-F02",
			"assessor_verdict",
			"owner_decision",
			"open_conditions",
			"gate_mode",
			"activation_owner",
			"closure_key",
			"counterpart_status",
			"review_basis",
			"demonstrability_disposition",
			"contract-only",
			"pending-integration",
			"override-accept",
			"and risk. Do not treat an override as demonstrated delivery.",
			"Demonstrated now",
			"Not demonstrated / pending integration",
			"Accepted risks and overrides",
			"Do not invent commands, credentials, deployments, endpoints, or proof.",
			"deduplication and user confirmation",
		},
		"template": e34F02DemoScriptTemplateWantForTest(),
	}
}

// e34F02DemoScriptTemplateWantForTest lists the substrings the embedded
// demo-script template must contain.
func e34F02DemoScriptTemplateWantForTest() []string {
	return []string{
		"Stakeholder value",
		"Source requirement or acceptance criterion",
		"Prerequisites and demo data",
		"Presenter actions",
		"Expected observable result",
		"Evidence type and path",
		"Evidence environment and date",
		"Acceptance/readiness classification",
		"Reset or recovery instructions",
		"Known limitations",
		"UI capture or recording",
		"CLI transcript",
		"API request/response plus resulting state",
		"SDK runnable example",
		"Pipeline artifact or data",
		"Infrastructure health or metric evidence",
		"Background trigger/log/result evidence",
	}
}

// e34F04QuestionManagementBundleWantForTest lists the substrings each embedded
// question-management bundle file must contain, keyed by file role.
func e34F04QuestionManagementBundleWantForTest() map[string][]string {
	return map[string][]string{
		"manifest": {"name: question-management", "ownership: canonical"},
		"index":    {"`question-management`", "durable Question lifecycle"},
		"skill": {
			"name: question-management",
			"materiality test",
			"non-material",
			"deduplication",
			"Search Questions for the decision phrase",
			"shark question create",
			"shark question configure-workflow",
			"shark related-docs add",
			"shark link Q### <entity-key>",
			"--type=question_blocks",
			"before adding a block",
			"Shark Attack",
			"solution-walkthrough",
			"owns Question creation",
			"local_clarification",
			"feature_change",
			"product_decision",
			"architecture_decision",
			"follow_up_work",
			"no_lasting_consequence",
			"Do not put credentials",
			"rendered prompts",
			"full transcripts",
			"unbounded chat history",
			"shark claim Q### --by=<current-responder> --json",
			"shark question respond Q### --session=<session-id>",
			"--responder=<current-responder>",
			"--summary=\"<bounded response>\"",
			"--evidence-pointer=<durable-record-path>",
			"shark release Q### --session=<session-id>",
			"shark question resolve Q### --resolution-owner=<resolution-owner>",
			"--resolution-kind=<resolution-kind>",
			"--resolution-pointer=<durable-record-path>",
			"--resolution-kind=no_lasting_consequence",
		},
	}
}

// assertI03I04ConsumptionForFileForTest runs the TC-003 I-03/I-04 consumption
// paragraph assertions against one embedded prompt file.
func assertI03I04ConsumptionForFileForTest(t *testing.T, rel string) {
	t.Helper()
	const (
		i03Marker = "skills/quality/workflows/defect-class-sweep.md"
		i04Marker = "skills/quality/workflows/state-space-coverage.md"
	)

	content := readEmbeddedString(t, rel)
	paragraphs := strings.Split(content, "\n\n")

	// AC-T1 requires ONE paragraph naming both shapes — locate it rather
	// than checking the whole file, so a future edit that scatters "I-03"
	// and "I-04" across unrelated sections (or drops the paragraph while
	// leaving a stray mention) fails here instead of passing.
	var consumptionParagraph string
	for _, p := range paragraphs {
		if strings.Contains(p, "I-03") && strings.Contains(p, "I-04") {
			consumptionParagraph = p
			break
		}
	}
	require.NotEmpty(t, consumptionParagraph,
		"%s must contain one paragraph naming both I-03 and I-04 (AC-T1)", rel)

	assert.Contains(t, consumptionParagraph, "DefectClassSweep",
		"%s's I-03/I-04 paragraph must name DefectClassSweep", rel)
	assert.Contains(t, consumptionParagraph, "ChangeImpactSet",
		"%s's I-03/I-04 paragraph must name ChangeImpactSet", rel)
	assert.Contains(t, consumptionParagraph, i03Marker,
		"%s's I-03/I-04 paragraph must point at the canonical I-03 workflow file, not restate it", rel)
	assert.Contains(t, consumptionParagraph, i04Marker,
		"%s's I-03/I-04 paragraph must point at the canonical I-04 workflow file, not restate it", rel)

	// The I-04 reference must be a bare pointer (mirrors E34-F07's own
	// TC-002/TC-003/TC-006 structural check) — no restated procedure, no
	// enumerated-list shape, bounded word count.
	assertBareStateSpaceReference(t, rel, content)

	// Negative case: the new paragraph itself must never restate either
	// workflow's procedure — no allowlist exception applies inside it.
	for _, phrase := range e34F08I03I04AnchorPhrases {
		assert.NotContains(t, consumptionParagraph, phrase,
			"%s's I-03/I-04 paragraph restates %q — reference the owning workflow file instead of restating its procedure",
			rel, phrase)
	}

	assertI03I04OutsideParagraphForTest(t, rel, content, consumptionParagraph)
}

// assertI03I04OutsideParagraphForTest asserts that no procedural anchor phrase
// appears outside the I-03/I-04 consumption paragraph.
func assertI03I04OutsideParagraphForTest(t *testing.T, rel, content, consumptionParagraph string) {
	t.Helper()
	paragraphs := strings.Split(content, "\n\n")

	// Outside the paragraph, the full enumeration must also be absent,
	// except the two phrases E34-F06 already wired in elsewhere in this
	// file as legitimate specific-section pointers.
	for _, p := range paragraphs {
		if p == consumptionParagraph {
			continue
		}
		for _, phrase := range e34F08I03I04AnchorPhrases {
			if e34F08PreexistingAnchorPhraseAllowlist[phrase] {
				continue
			}
			assert.NotContains(t, p, phrase,
				"%s contains %q outside the I-03/I-04 paragraph — a procedural anchor phrase owned by defect-class-sweep.md/state-space-coverage.md must not be restated",
				rel, phrase)
		}
	}
}

// assertInteractionMapMissingFieldCasesForTest runs the per-field "missing
// field" subtests of TestInteractionMapCompleteness against completeRow.
func assertInteractionMapMissingFieldCasesForTest(t *testing.T, completeRow InteractionRow, interactionMapCompletenessFixtureArch string) {
	t.Helper()
	cases := []struct {
		name      string
		mutate    func(r InteractionRow) InteractionRow
		wantField string
	}{
		{"producer", func(r InteractionRow) InteractionRow { r.Producer = ""; return r }, "producer"},
		{"consumer", func(r InteractionRow) InteractionRow { r.Consumers = nil; return r }, "consumer"},
		{"shape-source", func(r InteractionRow) InteractionRow { r.ShapeSource = ""; return r }, "shape-source"},
		{"payload", func(r InteractionRow) InteractionRow { r.Payload = ""; return r }, "payload"},
		{"style", func(r InteractionRow) InteractionRow { r.Style = ""; return r }, "style"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := tc.mutate(completeRow)
			errs := CheckInteractionMapCompleteness([]InteractionRow{row}, []byte(interactionMapCompletenessFixtureArch))
			require.Len(t, errs, 1, "expected exactly one completeness error; got: %v", errs)
			assert.True(t, errors.Is(errs[0], ErrInteractionRowFieldMissing),
				"missing %s must be reported as ErrInteractionRowFieldMissing; got: %v", tc.wantField, errs[0])
			assert.Contains(t, errs[0].Error(), tc.wantField, "error must name the missing field")
			assert.Contains(t, errs[0].Error(), row.ID, "error must name the row")
		})
	}
}
