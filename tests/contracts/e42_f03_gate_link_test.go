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
			x := tc003ReviewAfterFailure(t, tc003GateFindingProvider(t, tc.refuted, tc.links...))
			tc002AssertPreviewUnit(t, x.rounds["successor"].preview, "other.go", disposition, reason)
			tc002ApplyQA(t, x, "successor", "pass", "link-qa")
		})
	}
}

// tc003ReviewAfterFailure applies the failed review under test, then runs its
// successor.
func tc003ReviewAfterFailure(t *testing.T, provider string) *tc004Lifecycle {
	t.Helper()
	x := tc004NewLifecycle(t)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
	first, coverage := x.run(t, "first", "fail", nil)
	x.develop(t, "link-dev")
	require.NoError(t, os.WriteFile(filepath.Join(x.f.project, "candidate.go"), []byte("package p\n// successor\n"), 0600))
	x.run(t, "successor", "pass", x.unitManifest(t, first, coverage, "other.go"))
	return x
}
