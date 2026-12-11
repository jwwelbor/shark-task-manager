package runner

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// rawDecodeExemptions lists the functions that may call encoding/json decoding
// directly, each because its input cannot be read two ways.
var rawDecodeExemptions = map[string]string{
	"bug_review_json.go#decodeStrict":                         "the strict helper itself",
	"bug_review_active_event.go#activeBoundSummaryProvenance": "parent-written database note metadata",
	"bug_review_active_history.go#parseActiveHistorySummary":  "parent-written database note metadata",
	"bug_review_credit.go#approvalNoteFor":                    "parent-written database note metadata",
	"bug_review_credit_history.go#intervalSummary":            "parent-written database note metadata",
	"bug_review_credit_history.go#verifyIntervalSummaries":    "parent-written database note metadata",
	"bug_review_credit_history.go#intervalNoteBoundary":       "parent-written database note metadata",
	"bug_review_coverage_predecessor.go#failedCoverageNote":   "parent-written database note metadata",
	"bug_review_history_index.go#indexNotes":                  "parent-written database note metadata",
	"bug_approval.go#matchingApprovalNote":                    "parent-written database note metadata",
	"bug_candidate.go#UnmarshalJSON":                          "nested value of a scope already checked whole",
	"bug_candidate_paths.go#parseCandidatePaths":              "string array only; objects cannot decode",
	"bug_git_paths.go#UnmarshalJSON":                          "string array only; objects cannot decode",
	"claude_envelope.go#decodeClaudeEnvelope":                 "exact-case key switch that refuses duplicates",
	"claude_envelope.go#decodeClaudeValues":                   "scalar decode of members already split by key",
	"rework_evidence.go#gateEvidenceDigest":                   "envelope of an applied gate result, checked whole at ingestion",
	"rework_evidence.go#normalizeGateResult":                  "re-decode of parent-encoded canonical JSON",
	"rework_evidence.go#withoutOutcomeToken":                  "map decode of a reply whose outcome line recommendedOutcome accepted",
	"rework_blocker_history.go#decodeGateSummary":             "parent-written database note metadata",
	"rework_window.go#isGateSummaryNote":                      "parent-written database note metadata",
}

// A decode that skips the helper silently collapses duplicate members.
func TestTC003ReviewEvidenceDecodesRejectDuplicateMembers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.Contains(t, files, "bug_review_preview_units.go")
	used := map[string]bool{}
	for _, file := range files {
		if match, _ := filepath.Match("*_test.go", file); match {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		require.NoError(t, err)
		for _, decl := range parsed.Decls {
			name := file + "#"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				name += fn.Name.Name
			}
			if !decodesJSONDirectly(decl) {
				continue
			}
			require.Contains(t, rawDecodeExemptions, name, "%s decodes JSON without decodeReviewJSON or decodeStrict", name)
			used[name] = true
		}
	}
	require.Len(t, used, len(rawDecodeExemptions), "remove exemptions that no longer decode")
}

// Any reference counts, so passing json.Unmarshal as a value is caught too.
func decodesJSONDirectly(decl ast.Decl) bool {
	found := false
	ast.Inspect(decl, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "json" {
				found = found || selector.Sel.Name == "Unmarshal" || selector.Sel.Name == "NewDecoder"
			}
		}
		return true
	})
	return found
}
