package viewer_test

import (
	"strings"
	"testing"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

// TestViewerHTMLEntityViewHelpers verifies helper functions for the entity view
// are present. TC-VIS-08, TC-VIS-09.
func TestViewerHTMLEntityViewHelpers(t *testing.T) {
	content := string(viewer.ViewerHTML)

	helpers := []string{
		"findEntityByKey",
		"renderPropertiesPanel",
		"renderMarkdownPane",
		"showToast",
	}
	for _, fn := range helpers {
		if !strings.Contains(content, fn) {
			t.Errorf("viewer.html missing entity view helper function: %q", fn)
		}
	}
}

// TestViewerHTMLEntityViewToggle verifies that the Info/Transitions toggle
// buttons and the entityViewTab state variable are present. TC-VIS-08.
func TestViewerHTMLEntityViewToggle(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "entityViewTab") {
		t.Error("viewer.html missing 'entityViewTab' state variable")
	}
	if !strings.Contains(content, "ev-tab-info") {
		t.Error("viewer.html missing 'ev-tab-info' button id for Info tab")
	}
	if !strings.Contains(content, "ev-tab-transitions") {
		t.Error("viewer.html missing 'ev-tab-transitions' button id for Transitions tab")
	}
	if !strings.Contains(content, "toggle-btn") {
		t.Error("viewer.html missing 'toggle-btn' CSS class for Info/Transitions buttons")
	}
}

// TestViewerHTMLPropertiesPanelFields verifies that the properties panel
// renders the required metadata fields. TC-VIS-08.
func TestViewerHTMLPropertiesPanelFields(t *testing.T) {
	content := string(viewer.ViewerHTML)

	requiredFields := []string{
		"File Path",
		"Content Path",
		"props-grid",
		"props-label",
		"props-value",
		"copy-btn",
		"navigator.clipboard",
	}
	for _, field := range requiredFields {
		if !strings.Contains(content, field) {
			t.Errorf("viewer.html missing properties panel field/element: %q", field)
		}
	}
}

// TestViewerHTMLMarkdownRendering verifies that vendored Marked.js and DOMPurify
// script tags, sanitization wiring, and fail-closed logic are present. TC-VIS-09, TC-API-08.
func TestViewerHTMLMarkdownRendering(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Vendored script tags in <head> (no external CDN)
	if !strings.Contains(content, "/assets/vendor/marked.min.js") {
		t.Error("viewer.html missing vendored Marked.js script tag in <head>")
	}
	if !strings.Contains(content, "/assets/vendor/purify.min.js") {
		t.Error("viewer.html missing vendored DOMPurify script tag in <head>")
	}

	// marked.parse() sanitized by DOMPurify
	if !strings.Contains(content, "marked.parse(") {
		t.Error("viewer.html missing 'marked.parse()' call for markdown rendering")
	}
	if !strings.Contains(content, "DOMPurify.sanitize(") {
		t.Error("viewer.html missing 'DOMPurify.sanitize()' call for markdown rendering")
	}

	// Availability checks and fail-closed fallback
	if !strings.Contains(content, "typeof marked") {
		t.Error("viewer.html missing 'typeof marked' availability check")
	}
	if !strings.Contains(content, "typeof DOMPurify") {
		t.Error("viewer.html missing 'typeof DOMPurify' availability check")
	}
	if !strings.Contains(content, "Markdown renderer unavailable. Showing raw content.") {
		t.Error("viewer.html missing renderer-unavailable fallback warning banner text")
	}
	if !strings.Contains(content, "HTML sanitizer unavailable (DOMPurify missing). Refusing to render Markdown content.") {
		t.Error("viewer.html missing fail-closed sanitizer banner text")
	}

	// No content placeholder
	if !strings.Contains(content, "No content available for this entity.") {
		t.Error("viewer.html missing 'No content available for this entity.' placeholder")
	}
}

// TestViewerHTMLEntityViewPropertiesStatusBadge verifies that the properties
// panel renders status as a colored badge using getStatusColor. TC-VIS-08.
func TestViewerHTMLEntityViewPropertiesStatusBadge(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// renderPropertiesPanel must use status-badge class + getStatusColor
	if !strings.Contains(content, "status-badge") {
		t.Error("viewer.html missing 'status-badge' class in properties panel")
	}
}

// TestViewerHTMLEntityViewHistoryTable verifies that the transitions/history
// view renders a table with from/to badges. TC-VIS-08.
func TestViewerHTMLEntityViewHistoryTable(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "history-table") {
		t.Error("viewer.html missing 'history-table' CSS class in entity view history")
	}
	if !strings.Contains(content, "history-date") {
		t.Error("viewer.html missing 'history-date' CSS class in entity view history")
	}
	if !strings.Contains(content, "apiGetHistory") {
		t.Error("viewer.html missing 'apiGetHistory' call in entity view transitions tab")
	}
}

// TestViewerHTMLEntityViewFindEntityByKey verifies that findEntityByKey walks
// epics, features and tasks to locate entities. TC-VIS-08.
func TestViewerHTMLEntityViewFindEntityByKey(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "findEntityByKey") {
		t.Error("viewer.html missing 'findEntityByKey' helper")
	}
	// Must walk treeData
	if !strings.Contains(content, "treeData") {
		t.Error("viewer.html missing 'treeData' reference in findEntityByKey")
	}
}

// TestViewerHTMLDocViewImplemented verifies that renderDocView() is fully
// implemented (not a stub) and contains the required structural elements.
// TC-NAV-04: Clicking a doc node enters Doc View with plain markdown.
func TestViewerHTMLDocViewImplemented(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Must NOT still be a stub
	if strings.Contains(content, "Doc View — coming in Task 7") {
		t.Error("renderDocView() is still a stub — must be implemented in Task 7")
	}

	// Must have a doc_view section label
	if !strings.Contains(content, "=== DOC VIEW ===") {
		t.Error("viewer.html missing '=== DOC VIEW ===' section label")
	}

	// Doc View renders markdown pane (reuses renderMarkdownPane)
	if !strings.Contains(content, "renderMarkdownPane") {
		t.Error("viewer.html missing 'renderMarkdownPane' call in renderDocView")
	}

	// Shows doc title prominently
	if !strings.Contains(content, "ev-title") {
		t.Error("viewer.html missing 'ev-title' class for doc title in Doc View")
	}

	// Shows minimal props: path and parent
	if !strings.Contains(content, "doc-content-pane") {
		t.Error("viewer.html missing 'doc-content-pane' id for Doc View content area")
	}
}

// TestViewerHTMLNavigateToEntityAncestorExpansion verifies that navigateToEntity()
// expands ancestor nodes (epic → feature) before rendering.
// TC-NAV-02, TC-NAV-03: ancestor expansion for cross-view navigation.
func TestViewerHTMLNavigateToEntityAncestorExpansion(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// navigateToEntity must add to expandedEpics for feature/task navigation
	if !strings.Contains(content, "expandedEpics.add") {
		t.Error("viewer.html missing 'expandedEpics.add' call in navigateToEntity (ancestor expansion)")
	}

	// navigateToEntity must add to expandedFeatures for task navigation
	if !strings.Contains(content, "expandedFeatures.add") {
		t.Error("viewer.html missing 'expandedFeatures.add' call in navigateToEntity (ancestor expansion)")
	}

	// Must log a warning when key is not found (no-op safety guard)
	if !strings.Contains(content, "key not found in treeData") {
		t.Error("viewer.html missing 'key not found in treeData' warning in navigateToEntity")
	}
}

// TestViewerHTMLDocNodeRouting verifies that sidebar doc node clicks are routed
// to doc_view rather than entity_view. TC-NAV-04.
func TestViewerHTMLDocNodeRouting(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The sidebar click handler must distinguish doc nodes by CSS class
	if !strings.Contains(content, "tree-node-doc-epic") {
		t.Error("viewer.html missing 'tree-node-doc-epic' check in sidebar click handler")
	}
	if !strings.Contains(content, "tree-node-doc-feature") {
		t.Error("viewer.html missing 'tree-node-doc-feature' check in sidebar click handler")
	}

	// Doc nodes must route to doc_view state
	if !strings.Contains(content, "appState = 'doc_view'") {
		t.Error("viewer.html missing \"appState = 'doc_view'\" assignment for doc node clicks")
	}
}

// TestViewerHTMLEscapeKeyHandler verifies that the Escape key handler is
// registered and handles both entity_view and doc_view states. TC-KB-01.
func TestViewerHTMLEscapeKeyHandler(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Must listen for keydown event
	if !strings.Contains(content, "addEventListener('keydown'") {
		t.Error("viewer.html missing document.addEventListener('keydown') for keyboard handler")
	}

	// Must handle Escape key
	if !strings.Contains(content, `e.key === 'Escape'`) {
		t.Error("viewer.html missing e.key === 'Escape' check in keyboard handler")
	}

	// Must handle both entity_view and doc_view
	if !strings.Contains(content, "appState === 'entity_view' || appState === 'doc_view'") {
		t.Error("viewer.html missing combined entity_view/doc_view check in Escape handler")
	}

	// Must reset to dashboard on Escape
	if !strings.Contains(content, "appState = 'dashboard'") {
		t.Error("viewer.html missing \"appState = 'dashboard'\" reset in Escape handler")
	}
}

// =============================================================================
// E27-F08 Tests: Spec rename and properties panel rewrite
// =============================================================================

// TestViewerHTMLSpecTabLabel verifies that the toggle button reads "Spec" (not "Info").
// TC-F08-007, AC-002.1.
func TestViewerHTMLSpecTabLabel(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Button inner text must read ">Spec<"
	if !strings.Contains(content, ">Spec<") {
		t.Error("viewer.html missing \">Spec<\" button label — Info tab must be renamed to Spec")
	}

	// Old ">Info<" label must be absent (visual-only rename; ID is preserved)
	if strings.Contains(content, ">Info<") {
		t.Error("viewer.html still contains \">Info<\" button label — must be renamed to Spec")
	}

	// Internal ID must still be present
	if !strings.Contains(content, "ev-tab-info") {
		t.Error("viewer.html missing \"ev-tab-info\" button id — internal id must be preserved")
	}
}

// TestViewerHTMLSpecTabInternalId verifies that ev-tab-info ID and renderMarkdownPane
// are preserved after the rename. TC-F08-008, AC-002.2.
func TestViewerHTMLSpecTabInternalId(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "ev-tab-info") {
		t.Error("viewer.html missing \"ev-tab-info\" — internal tab ID must be preserved after Spec rename")
	}
	if !strings.Contains(content, "renderMarkdownPane") {
		t.Error("viewer.html missing \"renderMarkdownPane\" — Spec tab must still render markdown")
	}
}

// TestViewerHTMLSpecTabHistoryState verifies that pushNavState and the 'info' state
// value are preserved for history/hash compatibility. TC-F08-009, AC-002.3.
func TestViewerHTMLSpecTabHistoryState(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "pushNavState") {
		t.Error("viewer.html missing \"pushNavState\" — navigation history must be preserved")
	}
	// The internal tab state value 'info' must still be used
	if !strings.Contains(content, "'info'") {
		t.Error("viewer.html missing \"'info'\" tab state value — internal state must be preserved")
	}
}

// TestViewerHTMLPropertiesPanelEpicFields verifies that the rewritten properties panel
// includes epic-specific fields and the appendEpicFields function. TC-F08-010, AC-003.1.
func TestViewerHTMLPropertiesPanelEpicFields(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"appendEpicFields",
		"Priority",
		"Business Value",
		"Feature Rollup",
		"Approval Backlog",
		"approval_backlog_count",
		"feature_status_rollup",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing epic field marker: %q", marker)
		}
	}
}

// TestViewerHTMLPropertiesPanelFeatureFields verifies that the rewritten properties panel
// includes feature-specific fields and the appendFeatureFields function. TC-F08-011, AC-003.2.
func TestViewerHTMLPropertiesPanelFeatureFields(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"appendFeatureFields",
		"Execution Order",
		"execution_order",
		"workflow_position",
		"Phase Description",
		"phase_description",
		"Display Mode",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing feature field marker: %q", marker)
		}
	}
}

// TestViewerHTMLPropertiesPanelTaskFields verifies that the rewritten properties panel
// includes task-specific fields and the appendTaskFields function. TC-F08-012, AC-003.3.
func TestViewerHTMLPropertiesPanelTaskFields(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"appendTaskFields",
		"rejection_count",
		"verification_status",
		"tests_passed",
		"completed_at",
		"blocked_by",
		"Blocked By",
		"Blocks",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing task field marker: %q", marker)
		}
	}
}

// TestViewerHTMLPropertiesPanelBugFields verifies that the rewritten properties panel
// includes bug-specific fields and the appendBugFields function. TC-F08-013, AC-003.4.
func TestViewerHTMLPropertiesPanelBugFields(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"appendBugFields",
		"severity",
		"Severity",
		"assignee",
		"Assignee",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing bug field marker: %q", marker)
		}
	}
}

// TestViewerHTMLPropertiesPanelChangeCardFields verifies that the rewritten properties panel
// includes change card-specific fields and the appendChangeCardFields function. TC-F08-014, AC-003.5.
func TestViewerHTMLPropertiesPanelChangeCardFields(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"appendChangeCardFields",
		"change_card",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing change card field marker: %q", marker)
		}
	}
}

// TestViewerHTMLOrchestratorActionDisclosure verifies that the orchestrator action block
// uses a native <details> element that defaults to collapsed. TC-F08-015, AC-003.6, Scenario 5.
func TestViewerHTMLOrchestratorActionDisclosure(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"renderOrchestratorDetails",
		"<details",
		"<summary>Orchestrator Action</summary>",
		"orch-action",
		"orch-instruction",
		"orchestrator_action",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing orchestrator action marker: %q", marker)
		}
	}

	// The null guard must be present
	if !strings.Contains(content, "typeof oa !== 'object'") {
		t.Error("viewer.html missing null guard in renderOrchestratorDetails: \"typeof oa !== 'object'\"")
	}

	// The <details> must NOT have an open attribute — must be collapsed by default
	if strings.Contains(content, "<details open") {
		t.Error("viewer.html has \"<details open\" — orchestrator action block must be collapsed by default")
	}
}

// TestViewerHTMLPropertiesPanelNullGuard verifies that pushRow omits null/undefined/empty fields.
// TC-F08-016, AC-003.7.
func TestViewerHTMLPropertiesPanelNullGuard(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "function pushRow") {
		t.Error("viewer.html missing \"function pushRow\" — helper must be defined")
	}
	// The guard must check for null/undefined/empty
	if !strings.Contains(content, "valueHtml === null") {
		t.Error("viewer.html missing null guard in pushRow: \"valueHtml === null\"")
	}
}

// TestViewerHTMLPropertiesPanelStatusBadge verifies that the rewritten panel uses
// statusBadgeCell and getContrastColor for status rendering. TC-F08-017, AC-003.8.
func TestViewerHTMLPropertiesPanelStatusBadge(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "statusBadgeCell") {
		t.Error("viewer.html missing \"statusBadgeCell\" helper function")
	}
	if !strings.Contains(content, "getContrastColor") {
		t.Error("viewer.html missing \"getContrastColor\" call in properties panel")
	}
}

// TestViewerHTMLPropertiesPanelCopyButton verifies that copyBtn helper is present
// for File Path and Content Path. TC-F08-018, AC-003.9.
func TestViewerHTMLPropertiesPanelCopyButton(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, "copyBtn") {
		t.Error("viewer.html missing \"copyBtn\" helper function in properties panel")
	}
	if !strings.Contains(content, "navigator.clipboard") {
		t.Error("viewer.html missing \"navigator.clipboard\" — copy button implementation required")
	}
}
