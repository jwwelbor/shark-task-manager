package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// tc003GateFindingProvider adds result-level findings to the failed review's
// GateResult, one per link list, and can refute the packet decision they name.
func tc003GateFindingProvider(t *testing.T, refuted bool, links ...string) string {
	t.Helper()
	var block strings.Builder
	block.WriteString("if os.environ.get('TC004_FINDING') == 'yes':\n    envelope['gate_result']['findings']=[")
	for i, link := range links {
		block.WriteString("{'severity':'blocker','class_key':'wrong-result','class_statement':'candidate returns a wrong result','fingerprint':'wrong-result-" + string(rune('a'+i)) + "','disposition':'open'" + link + "},")
	}
	block.WriteString("]\n")
	const write = "pathlib.Path(os.environ['TC004_RESULT'])"
	provider := strings.Replace(tc004Provider, write, block.String()+write, 1)
	require.NotEqual(t, tc004Provider, provider)
	if refuted {
		changed := strings.Replace(provider, "disposition='open', reason='confirmed'", "disposition='refuted', reason='disproved by evidence'", 1)
		require.NotEqual(t, provider, changed)
		provider = changed
	}
	return provider
}

// tc003LinkedLink names the packet decision the provider emits on candidate.go.
const tc003LinkedLink = ",'review_finding_ids':['F-1']"

func TestTC003AppliedFailedReviewCarriesOnlyWithValidFindingLinks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		links   []string
		refuted bool
		carried bool
	}{
		{name: "linked", links: []string{tc003LinkedLink}, carried: true},
		{name: "unlinked", links: []string{""}},
		{name: "duplicate", links: []string{tc003LinkedLink, tc003LinkedLink}},
		{name: "unknown", links: []string{",'review_finding_ids':['F-9']"}},
		{name: "refuted", links: []string{tc003LinkedLink}, refuted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			disposition, reason := "fresh", "unknown finding scope in review history"
			if tc.carried {
				disposition, reason = "carried", ""
			}
			x := tc003ReviewAfterValidFailure(t, tc003GateFindingProvider(t, tc.refuted, tc.links...))
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", disposition, reason)
			tc002ApplyQA(t, x, "successor", "pass", "link-qa")
		})
	}
}

// tc003ReviewAfterValidFailure runs a validly linked failed review, then the
// failed review under test, then its successor. The first review postdates the
// fixture's forced setup step, so the second one's own cause is reported.
func tc003ReviewAfterValidFailure(t *testing.T, provider string) *tc004Lifecycle {
	t.Helper()
	x := tc004NewLifecycle(t)
	install := func(source string) {
		require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(source), 0700))
	}
	candidate := func(body string) {
		require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n"+body), 0600))
	}
	install(tc003GateFindingProvider(t, false, tc003LinkedLink))
	x.run(t, "first", "fail", nil)
	x.develop(t, "link-dev-first")
	install(provider)
	candidate("// under test\n")
	// Only the "first" label emits findings.
	second, coverage := x.run(t, "first", "fail", nil)
	x.develop(t, "link-dev-second")
	candidate("// successor\n")
	x.run(t, "successor", "pass", x.unitManifest(t, second, coverage, "other.go"))
	return x
}
