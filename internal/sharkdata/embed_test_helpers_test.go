package sharkdata

import (
	"errors"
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
