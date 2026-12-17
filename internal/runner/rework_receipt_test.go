package runner

// TC-C20: capture and observation receipts are not the gate failure, so they
// never make an unchanged rework look new.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
)

var receiptKinds = []string{
	"bug_parent_triage_observation", "bug_review_scope", "bug_review_report", "bug_review_decisions",
	"bug_review_angles", "bug_review_material_impacts", "bug_review_material_dispositions",
}

// capture writes one review artifact into the excluded run directory and
// returns the reference a worker would cite.
func (rig *reworkRig) capture(name, kind string, value any) string {
	data, err := json.Marshal(value)
	require.NoError(rig.t, err)
	pointer := ".shark/runs/capture/" + name
	reworkWrite(rig.t, rig.repo, pointer, string(data))
	return fmt.Sprintf(`{"kind":%q,"pointer":%q,"summary":"sha256:%x"}`, kind, pointer, sha256.Sum256(data))
}

// A QA rework carries the accepted code review's receipts, which change with
// every new review.
func TestB092_C20_QAReworkWithNewReviewReceiptsPauses(t *testing.T) {
	rig := newReworkRig(t, "bug", "qa")
	// A worker may cite an observation at QA only under an admission, which
	// does not run its replay checks on a rework outcome.
	rig.coordinator.Admission = func(context.Context, gatepersist.Request) error { return nil }
	rig.reply = func(status string, visit int) string {
		if status != "qa" {
			return rig.render(status, "pass", "done")
		}
		var refs []string
		for _, kind := range []string{"bug_review_scope", "bug_parent_triage_observation", "bug_review_material_impacts", "bug_review_material_dispositions"} {
			refs = append(refs, rig.capture(fmt.Sprintf("%d-%s.json", visit, kind), kind, visit))
		}
		return reworkEnvelope("fail", "gate finding", refs...)
	}

	result := rig.run()

	assert.Equal(t, "paused", result.Outcome, "run error: %s", result.Error)
	assert.Equal(t, "development", result.FinalStatus)
	assert.Equal(t, []string{"qa", "development", "code_review", "qa"}, rig.statuses())
}

func receiptDigest(t *testing.T, refs ...string) string {
	t.Helper()
	route := reworkRoute{outcome: "fail", role: gateRole, configured: "development", applied: "development"}
	digest, err := gateEvidenceDigest([]byte(reworkEnvelope("fail", "gate finding", refs...)), route)
	require.NoError(t, err)
	return digest
}

func evidenceRef(kind, pointer string, content int) string {
	return fmt.Sprintf(`{"kind":%q,"pointer":%q,"summary":"sha256:%064d"}`, kind, pointer, content)
}

func TestB092_C20_ReceiptKindsStayOutOfEvidenceIdentity(t *testing.T) {
	absent := receiptDigest(t)
	for _, kind := range receiptKinds {
		t.Run(kind, func(t *testing.T) {
			first := receiptDigest(t, evidenceRef(kind, "docs/a.json", 1))
			assert.Equal(t, absent, first, "present or absent")
			assert.Equal(t, first, receiptDigest(t, evidenceRef(kind, "docs/b.json", 2)), "pointer and bytes")
		})
	}
}

func TestB092_C06_C20_RetainedReferencesStayInEvidenceIdentity(t *testing.T) {
	for _, kind := range []string{"plan_review_report", "bug_repair_plan", "bug_review_baseline", "custom"} {
		base := receiptDigest(t, evidenceRef(kind, ".shark/runs/run-a/report.md", 1))
		assert.NotEqual(t, receiptDigest(t), base, kind)
		assert.NotEqual(t, base, receiptDigest(t, evidenceRef(kind, ".shark/runs/run-a/report.md", 2)), kind+" summary")
		assert.NotEqual(t, base, receiptDigest(t, evidenceRef(kind, ".shark/runs/run-b/report.md", 1)), kind+" pointer is verbatim")
	}
	route := reworkRoute{outcome: "fail", role: gateRole, configured: "development", applied: "development"}
	changed := strings.Replace(reworkEnvelope("fail", "gate finding"), "gate finding", "other finding", 1)
	digest, err := gateEvidenceDigest([]byte(changed), route)
	require.NoError(t, err)
	assert.NotEqual(t, receiptDigest(t), digest, "changed summary")
}

// The parent observation keeps its shape check before it is left out.
func TestB092_C20_C22_InvalidTriageDigestIsRejected(t *testing.T) {
	route := reworkRoute{outcome: "fail", role: gateRole}
	for name, summary := range map[string]string{
		"missing":      "",
		"short":        "sha256:00",
		"not hex":      "sha256:" + strings.Repeat("z", 64),
		"no algorithm": strings.Repeat("0", 71),
	} {
		ref := fmt.Sprintf(`{"kind":"bug_parent_triage_observation","pointer":"p","summary":%q}`, summary)
		_, err := gateEvidenceDigest([]byte(reworkEnvelope("fail", "gate finding", ref)), route)
		assert.ErrorContains(t, err, "content digest", name)
	}
}
