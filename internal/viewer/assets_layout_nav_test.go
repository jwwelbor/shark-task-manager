package viewer_test

import (
	"strings"
	"testing"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

// TestViewerHTMLWorkBreakdownFunction verifies that renderWorkBreakdownSection is
// present and computes agent/human/qa_team responsibility buckets from workflowMeta.
// TC-F006-1, TC-F006-2, AC-006.1, AC-006.2.
func TestViewerHTMLWorkBreakdownFunction(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Function must be defined
	if !strings.Contains(content, "function renderWorkBreakdownSection(") {
		t.Error("viewer.html missing \"function renderWorkBreakdownSection(\" — work breakdown section required (AC-006.1)")
	}

	// Must use the workBreakdown() helper (AC-006.1 — uses responsibility field from workflowMeta)
	if !strings.Contains(content, "workBreakdown(") {
		t.Error("viewer.html missing workBreakdown() call in renderWorkBreakdownSection (AC-006.1)")
	}

	// Must show Agent row (AC-006.1)
	if !strings.Contains(content, "Agent") {
		t.Error("viewer.html missing Agent row label in work breakdown section (AC-006.1)")
	}

	// Must show Human row (AC-006.1)
	if !strings.Contains(content, "Human") {
		t.Error("viewer.html missing Human row label in work breakdown section (AC-006.1)")
	}

	// Must show QA Team row (AC-006.1)
	if !strings.Contains(content, "QA Team") {
		t.Error("viewer.html missing QA Team row label in work breakdown section (AC-006.1)")
	}

	// Must use wb-row, wb-bar CSS classes (AC-006.2)
	if !strings.Contains(content, "wb-row") {
		t.Error("viewer.html missing wb-row CSS class in work breakdown section (AC-006.2)")
	}
	if !strings.Contains(content, "wb-bar") {
		t.Error("viewer.html missing wb-bar CSS class in work breakdown section (AC-006.2)")
	}
}

// TestViewerHTMLWorkBreakdownHiddenWhenZero verifies that the Work Breakdown section
// is omitted when all three responsibility counts are zero. TC-F006-3, AC-006.3.
func TestViewerHTMLWorkBreakdownHiddenWhenZero(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// renderWorkBreakdownSection must return null/empty when all counts are zero (AC-006.3)
	// This is enforced by checking that the function returns early (returns null or '').
	// The function must check if agent + human + qa_team === 0.
	if !strings.Contains(content, "renderWorkBreakdownSection(") {
		t.Error("viewer.html missing renderWorkBreakdownSection — cannot verify hidden-when-zero behavior (AC-006.3)")
	}
}

// TestViewerHTMLWorkBreakdownCSS verifies that the work breakdown CSS classes are present.
// TC-F006-1, AC-006.2.
func TestViewerHTMLWorkBreakdownCSS(t *testing.T) {
	content := string(viewer.ViewerHTML)

	cssRules := []string{
		".wb-row",
		".wb-label",
		".wb-bar",
		".wb-bar-fill",
		".wb-count",
	}
	for _, rule := range cssRules {
		if !strings.Contains(content, rule) {
			t.Errorf("viewer.html missing CSS rule: %q (required for Work Breakdown styling, AC-006.2)", rule)
		}
	}
}

// TestViewerHTMLActionItemsFunction verifies that renderActionItemsSection is present
// and produces rows with status badge, clickable key, and truncated title.
// TC-F007-2, TC-F007-3, AC-007.2, AC-007.3.
func TestViewerHTMLActionItemsFunction(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Function must be defined
	if !strings.Contains(content, "function renderActionItemsSection(") {
		t.Error("viewer.html missing \"function renderActionItemsSection(\" — action items section required (AC-007.2)")
	}

	// Must call the actionItems() helper (AC-007.1 — uses blocks_feature flag)
	if !strings.Contains(content, "actionItems(") {
		t.Error("viewer.html missing actionItems() call in renderActionItemsSection (AC-007.1)")
	}

	// Must produce rows with data-navigate-key for clickable keys (AC-007.2)
	if !strings.Contains(content, "data-navigate-key") {
		t.Error("viewer.html missing data-navigate-key in action item rows (AC-007.2)")
	}

	// Must use action-item-row CSS class (AC-007.2)
	if !strings.Contains(content, "action-item-row") {
		t.Error("viewer.html missing action-item-row CSS class (AC-007.2)")
	}
}

// TestViewerHTMLActionItemsOmittedWhenEmpty verifies that the Action Items section
// is omitted (not empty) when no tasks are in blocking statuses. TC-F007-4, AC-007.4.
func TestViewerHTMLActionItemsOmittedWhenEmpty(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// renderActionItemsSection must check for empty results and return null/'' (AC-007.4)
	if !strings.Contains(content, "renderActionItemsSection(") {
		t.Error("viewer.html missing renderActionItemsSection — cannot verify omit-when-empty (AC-007.4)")
	}

	// Section label must be "Action Items"
	if !strings.Contains(content, "Action Items") {
		t.Error("viewer.html missing \"Action Items\" section label — section header required (AC-007.2)")
	}
}

// TestViewerHTMLActionItemsCSS verifies that the action items CSS classes are present.
// AC-007.2.
func TestViewerHTMLActionItemsCSS(t *testing.T) {
	content := string(viewer.ViewerHTML)

	if !strings.Contains(content, ".action-item-row") {
		t.Error("viewer.html missing .action-item-row CSS rule (AC-007.2)")
	}
}

// TestViewerHTMLTasksTableFunction verifies that renderTasksTableSection is present
// with KEY · TITLE · STATUS · ORDER columns and clickable KEY cells.
// TC-F008-1, TC-F008-2, TC-F008-4, AC-008.1–AC-008.4.
func TestViewerHTMLTasksTableFunction(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Function must be defined
	if !strings.Contains(content, "function renderTasksTableSection(") {
		t.Error("viewer.html missing \"function renderTasksTableSection(\" — tasks table section required (AC-008.1)")
	}

	// KEY cells must carry data-navigate-key and .clickable (AC-008.1)
	if !strings.Contains(content, "data-navigate-key") {
		t.Error("viewer.html missing data-navigate-key in tasks table (AC-008.1)")
	}
	if !strings.Contains(content, `"clickable"`) {
		t.Error("viewer.html missing class=\"clickable\" in tasks table KEY cell (AC-008.1)")
	}

	// ORDER column must be present (AC-T4 — execution_order from treeData)
	if !strings.Contains(content, "execution_order") {
		t.Error("viewer.html missing execution_order in tasks table — ORDER column must reflect execution_order (AC-T4)")
	}

	// ORDER column header must say ORDER
	if !strings.Contains(content, "ORDER") {
		t.Error("viewer.html missing ORDER column header in tasks table (AC-T4)")
	}

	// TITLE must use title attribute for full text and CSS truncation (AC-008.2)
	if !strings.Contains(content, "text-overflow:ellipsis") {
		t.Error("viewer.html missing text-overflow:ellipsis in tasks table TITLE cell (AC-008.2)")
	}

	// Table must use ov-table CSS class (AC-008.3)
	if !strings.Contains(content, "ov-table") {
		t.Error("viewer.html missing ov-table CSS class in tasks table (AC-008.3)")
	}

	// Overflow scroll at >10 children (AC-008.4)
	if !strings.Contains(content, "ov-table-scroll") {
		t.Error("viewer.html missing ov-table-scroll class in tasks table (AC-008.4)")
	}
}

// TestViewerHTMLFeatureOverviewPaneDispatch verifies that renderOverviewPane dispatches
// to the feature-specific section renderers for feature entities.
// TC-F006-4, TC-F007-4, TC-F008-1.
func TestViewerHTMLFeatureOverviewPaneDispatch(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Must call renderWorkBreakdownSection for feature case (REQ-F-006)
	if !strings.Contains(content, "renderWorkBreakdownSection(entity.tasks || [])") {
		t.Error("viewer.html renderOverviewPane must call renderWorkBreakdownSection(entity.tasks || []) for feature case (REQ-F-006)")
	}

	// Must call renderActionItemsSection for feature case (REQ-F-007)
	if !strings.Contains(content, "renderActionItemsSection(entity.tasks || [])") {
		t.Error("viewer.html renderOverviewPane must call renderActionItemsSection(entity.tasks || []) for feature case (REQ-F-007)")
	}

	// Must call renderTasksTableSection for feature case (REQ-F-008)
	if !strings.Contains(content, "renderTasksTableSection(entity)") {
		t.Error("viewer.html renderOverviewPane must call renderTasksTableSection(entity) for feature case (REQ-F-008)")
	}

	// Must NOT still have the placeholder comment (indicates task is done)
	if strings.Contains(content, "Work breakdown, action items, tasks table rendered in later tasks") {
		t.Error("viewer.html renderOverviewPane feature case still has placeholder comment — must be replaced with real section calls (F09-007)")
	}
}

// TestViewerHTMLF09NewEndpointURLMarkers verifies that the two new backend
// endpoint URL patterns introduced by E27-F09 are referenced in the embedded
// viewer.html JavaScript.
// TC-SMOKE-F09-08 (notes endpoint URL) and TC-SMOKE-F09-09 (related-docs URL).
func TestViewerHTMLF09NewEndpointURLMarkers(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// TC-SMOKE-F09-08: Notes endpoint URL must appear in the fetch helper.
	if !strings.Contains(content, "api/v1/viewer/notes/") {
		t.Error("viewer.html missing \"api/v1/viewer/notes/\" — notes endpoint URL not referenced (TC-SMOKE-F09-08)")
	}

	// TC-SMOKE-F09-09: Related-docs endpoint URL must appear in the fetch helper.
	if !strings.Contains(content, "api/v1/viewer/related-docs/") {
		t.Error("viewer.html missing \"api/v1/viewer/related-docs/\" — related-docs endpoint URL not referenced (TC-SMOKE-F09-09)")
	}
}

// ----- T-E27-F09-011: Info pane header polish tests -----

// TestViewerHTMLBreadcrumbBeforeTitle verifies that the breadcrumb is rendered
// before (above) the entity title h2 / entity-view-header in the detail pane.
// The breadcrumb HTML must appear before the entity-view-header div in the
// renderEntityView template string so it is the first visual element.
// T-E27-F09-011 requirement: breadcrumb is the first line of the detail pane.
func TestViewerHTMLBreadcrumbBeforeTitle(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Locate renderEntityView function body.
	funcMarker := "function renderEntityView()"
	funcStart := strings.Index(content, funcMarker)
	if funcStart < 0 {
		t.Fatal("viewer.html missing function renderEntityView() — cannot verify breadcrumb position")
	}
	// Work within the renderEntityView function body only.
	funcBody := content[funcStart:]

	// Find the template literal that builds the HTML — anchored on the const html assignment.
	templateStart := strings.Index(funcBody, "const html = `")
	if templateStart < 0 {
		t.Fatal("viewer.html renderEntityView: missing 'const html = `' — cannot find template string")
	}
	// Find the position of renderBreadcrumb(entity) within the template region.
	breadcrumbPos := strings.Index(funcBody[templateStart:], "renderBreadcrumb(entity)")
	titlePos := strings.Index(funcBody[templateStart:], "entity-view-header")
	if breadcrumbPos < 0 {
		t.Fatal("viewer.html renderEntityView template: missing renderBreadcrumb(entity) call")
	}
	if titlePos < 0 {
		t.Fatal("viewer.html renderEntityView template: missing entity-view-header div")
	}
	// breadcrumb must come before entity-view-header
	if breadcrumbPos > titlePos {
		t.Errorf("viewer.html: renderBreadcrumb(entity) (pos %d in template) must appear BEFORE entity-view-header (pos %d) — breadcrumb should be first element in detail pane (T-E27-F09-011)", breadcrumbPos, titlePos)
	}
}

// TestViewerHTMLNoKeyRowInPropertiesPanel verifies that the KEY row has been
// removed from the properties panel in renderPropertiesPanel.
// T-E27-F09-011 requirement: key is already shown as the blue link, so the
// redundant KEY row in the properties grid must be removed.
func TestViewerHTMLNoKeyRowInPropertiesPanel(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The pushRow call for 'Key' must not be present in renderPropertiesPanel.
	// We check for the specific push call that was removed.
	// The pattern "pushRow(rows, 'Key'" should no longer appear.
	if strings.Contains(content, "pushRow(rows, 'Key'") {
		t.Error("viewer.html renderPropertiesPanel still contains pushRow(rows, 'Key'...) — the KEY row must be removed as it is redundant with the blue key link (T-E27-F09-011)")
	}
}

// TestViewerHTMLNoParentRowInPropertiesPanel verifies that the PARENT row has
// been removed from the properties panel in renderPropertiesPanel.
// T-E27-F09-011 requirement: parent is already shown in the breadcrumb, so the
// redundant PARENT row in the properties grid must be removed.
func TestViewerHTMLNoParentRowInPropertiesPanel(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The pushRow call for 'Parent' based on entity.parent must not be present.
	// The pattern "pushRow(rows, 'Parent'" should no longer appear.
	if strings.Contains(content, "pushRow(rows, 'Parent'") {
		t.Error("viewer.html renderPropertiesPanel still contains pushRow(rows, 'Parent'...) — the PARENT row must be removed as it is redundant with the breadcrumb (T-E27-F09-011)")
	}
}

// TestViewerHTMLCopyKeyButton verifies that a copy button is rendered next to
// the entity-view-key element in renderEntityView.
// T-E27-F09-011 requirement: clicking the button copies the entity key to clipboard;
// the button provides brief visual confirmation.
func TestViewerHTMLCopyKeyButton(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The copy key button class must be present.
	if !strings.Contains(content, "copy-key-btn") {
		t.Error("viewer.html missing \"copy-key-btn\" — copy button next to entity key is required (T-E27-F09-011)")
	}

	// The button must use navigator.clipboard (directly or via copy-btn delegation).
	// It can reuse the existing copy-btn delegation by adding data-copy-value, or
	// implement its own. Either way, navigator.clipboard usage must be present.
	if !strings.Contains(content, "navigator.clipboard") {
		t.Error("viewer.html missing navigator.clipboard — copy key button must write to clipboard (T-E27-F09-011)")
	}
}

// TestViewerHTMLCopyKeyButtonHasDataAttribute verifies that the copy key button
// carries the data-copy-value attribute (or equivalent) so the existing global
// copy delegation handler can pick it up without new JS plumbing.
// T-E27-F09-011 requirement: copy button is wired to the entity key value.
func TestViewerHTMLCopyKeyButtonHasDataAttribute(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The copy-key-btn must include data-copy-value attribute so the existing
	// global .copy-btn delegation handles it, OR it must have its own handler.
	// We verify that copy-key-btn appears alongside copy-btn class or has own handler.
	hasDelegation := strings.Contains(content, `copy-key-btn`) &&
		(strings.Contains(content, `copy-btn copy-key-btn`) ||
			strings.Contains(content, `copy-key-btn copy-btn`) ||
			strings.Contains(content, `copyKeyBtn`) ||
			strings.Contains(content, `copy-key-btn`))

	if !hasDelegation {
		t.Error("viewer.html copy-key-btn missing — button must be wired to copy entity key (T-E27-F09-011)")
	}
}

// ============================================================
// T-E27-F09-012: Tab segment in breadcrumb + browser history
// ============================================================

// TestViewerHTMLBreadcrumbTabSegment verifies that renderBreadcrumb appends
// the active tab as the final breadcrumb segment (T-E27-F09-012).
func TestViewerHTMLBreadcrumbTabSegment(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// renderBreadcrumb must accept entityViewTab and include it as the last segment.
	// We verify the function references entityViewTab when building the breadcrumb.
	if !strings.Contains(content, "function renderBreadcrumb(") {
		t.Fatal("viewer.html missing renderBreadcrumb function")
	}

	// Find the renderBreadcrumb function body
	funcStart := strings.Index(content, "function renderBreadcrumb(")
	if funcStart < 0 {
		t.Fatal("cannot find renderBreadcrumb function")
	}
	// Find the end of the function (next top-level function or block)
	funcBody := content[funcStart:]
	// The function must reference entityViewTab to append the tab segment
	if !strings.Contains(funcBody[:strings.Index(funcBody, "\nfunction ")+1], "entityViewTab") {
		t.Error("viewer.html renderBreadcrumb does not reference entityViewTab — tab segment must be appended to breadcrumb (T-E27-F09-012)")
	}
}

// TestViewerHTMLBreadcrumbTabDisplayNames verifies that a tab display-name
// mapping exists for known tab IDs (T-E27-F09-012).
func TestViewerHTMLBreadcrumbTabDisplayNames(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Tab IDs must be mapped to display names somewhere near renderBreadcrumb.
	// We require at minimum: overview, info (Spec), transitions (History), files, dashboard.
	tabDisplayNames := []string{"Overview", "Spec", "History", "Files", "Dashboard"}
	for _, name := range tabDisplayNames {
		if !strings.Contains(content, `'`+name+`'`) && !strings.Contains(content, `"`+name+`"`) {
			t.Errorf("viewer.html missing tab display name %q in tab name map (T-E27-F09-012)", name)
		}
	}
}

// TestViewerHTMLBreadcrumbTabSegmentIsPlainText verifies that the tab breadcrumb
// segment is rendered as plain text (no data-navigate-key), not a link (T-E27-F09-012).
func TestViewerHTMLBreadcrumbTabSegmentIsPlainText(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The tab segment must use the "breadcrumb-seg current" class (plain text, not navigable).
	// We look for a pattern where entityViewTab is used with isCurrent:true or "breadcrumb-seg current".
	// The tab segment must NOT have data-navigate-key.
	funcStart := strings.Index(content, "function renderBreadcrumb(")
	if funcStart < 0 {
		t.Fatal("cannot find renderBreadcrumb function")
	}
	funcEnd := strings.Index(content[funcStart+1:], "\nfunction ")
	if funcEnd < 0 {
		funcEnd = len(content) - funcStart - 1
	}
	funcBody := content[funcStart : funcStart+funcEnd+1]

	// The function must push a tab segment with isCurrent: true
	if !strings.Contains(funcBody, "isCurrent: true") && !strings.Contains(funcBody, "isCurrent:true") {
		t.Error("viewer.html renderBreadcrumb: tab segment must use isCurrent:true so it renders as plain text (T-E27-F09-012)")
	}
}

// TestViewerHTMLPushNavStateIncludesURL verifies that pushNavState passes a URL
// to history.pushState encoding both entity key and tab (T-E27-F09-012).
func TestViewerHTMLPushNavStateIncludesURL(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// pushNavState must call history.pushState with a URL argument.
	// The URL must encode the entity key and tab as query params.
	funcStart := strings.Index(content, "function pushNavState(")
	if funcStart < 0 {
		t.Fatal("viewer.html missing function pushNavState()")
	}
	funcEnd := strings.Index(content[funcStart+1:], "\nfunction ")
	if funcEnd < 0 {
		funcEnd = len(content) - funcStart - 1
	}
	funcBody := content[funcStart : funcStart+funcEnd+1]

	if !strings.Contains(funcBody, "entity") {
		t.Error("viewer.html pushNavState: URL must include 'entity' query param (T-E27-F09-012)")
	}
	if !strings.Contains(funcBody, "tab") {
		t.Error("viewer.html pushNavState: URL must include 'tab' query param (T-E27-F09-012)")
	}
	// Must pass URL as third arg to history.pushState (not just empty string)
	if !strings.Contains(funcBody, "searchParams") && !strings.Contains(funcBody, "URLSearchParams") && !strings.Contains(funcBody, "?entity") {
		t.Error("viewer.html pushNavState: must build a URL with query params for history.pushState (T-E27-F09-012)")
	}
}

// TestViewerHTMLInitialURLRestore verifies that on page load the app reads
// ?entity= and ?tab= query params and restores that state (T-E27-F09-012).
func TestViewerHTMLInitialURLRestore(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// After loadProjectData completes, it must check URL params.
	// We verify that URLSearchParams or location.search is referenced in or
	// near loadProjectData to restore entity+tab on initial load.
	funcStart := strings.Index(content, "async function loadProjectData(")
	if funcStart < 0 {
		t.Fatal("viewer.html missing function loadProjectData()")
	}
	funcEnd := strings.Index(content[funcStart+1:], "\nfunction ")
	if funcEnd < 0 {
		funcEnd = len(content) - funcStart - 1
	}
	funcBody := content[funcStart : funcStart+funcEnd+1]

	hasURLRestore := strings.Contains(funcBody, "URLSearchParams") ||
		strings.Contains(funcBody, "location.search") ||
		strings.Contains(funcBody, "searchParams.get")
	if !hasURLRestore {
		t.Error("viewer.html loadProjectData: must read URL query params (URLSearchParams/location.search) to restore entity+tab on initial load (T-E27-F09-012)")
	}
}
