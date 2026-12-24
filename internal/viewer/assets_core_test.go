package viewer_test

import (
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

// TestViewerHTMLEmbedded verifies that the go:embed directive populated
// ViewerHTML and that it contains the structural markers required by the SPA.
// TC-SMOKE-01 (full marker set verified once renderSidebar added in Task 3).
func TestViewerHTMLEmbedded(t *testing.T) {
	if len(viewer.ViewerHTML) == 0 {
		t.Fatal("ViewerHTML is empty — go:embed failed")
	}
	shell := string(viewer.ViewerHTML)
	if !strings.Contains(shell, `<script type="module" src="/assets/js/app.js"></script>`) {
		t.Error("viewer.html shell missing module entry script tag")
	}
	content := viewerHTMLContent()

	// Markers present after Task 1 + Task 2
	required := []string{
		"<!DOCTYPE html>",
		// module script tag verified on viewer.ViewerHTML shell below
		"STATUS_COLORS",
		"getStatusColor",
		"renderDashboard",
		"renderSprintMode",
		"renderSprintOverview",
		"renderSprintTree",
		"renderEntityView",
		"renderPickFolder",
		"fetchSprintOverview",
		"api/v1/viewer",
	}
	for _, marker := range required {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing required marker: %q", marker)
		}
	}
}

func TestHydrateHierarchyTasksCapsConcurrentRequests(t *testing.T) {
	fn := extractJSFunction(t, viewerHTMLContent(), "async function hydrateHierarchyTasks(hierarchy, tags)")
	requireViewerHTMLMarkers(t, fn, "hydrateHierarchyTasks concurrency cap",
		"const maxConcurrentHydrations = 6;",
		"const workerCount = Math.min(maxConcurrentHydrations, featuresToHydrate.length);",
		"Array.from({ length: workerCount }, hydrateNextFeature)",
		"feature.tasks = [];",
		"if (!feature.key) continue;",
		"const tasks = await apiGetFeatureTasks(feature.key, tags);",
		"feature.tasks = tasks;",
		"catch {",
		"best-effort: leave feature.tasks as [] on failure",
	)
	if strings.Contains(fn, "await Promise.all(fetches)") {
		t.Error("hydrateHierarchyTasks must not start one request per feature without a concurrency cap")
	}
}

// TestViewerHTMLContainsRequiredClasses verifies that key CSS IDs and class
// names used by the JavaScript are present in the HTML.
// TC-SMOKE-02.
func TestViewerHTMLContainsRequiredClasses(t *testing.T) {
	content := viewerHTMLContent()
	required := []string{
		`id="sidebar"`,
		`id="content"`,
		`id="header"`,
		"pick-folder",    // Pick Folder screen section
		"status-dot",     // Status indicator dots
		"status-badge",   // Status badge pills
		"tree-node",      // Sidebar tree nodes
		"markdown-body",  // Markdown content container
		"history-drawer", // History/transitions panel
	}
	for _, marker := range required {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing required CSS class or ID: %q", marker)
		}
	}
}

// TC-001..017, TC-021, TC-024..025, TC-031..034, TC-036: the grouped
// navigation is content-only behavior, so these assertions guard the rendered
// SPA contracts that are exercised in the browser UAT plan.
func TestViewerHTMLGroupedArtifactNavigation_TCE27F16(t *testing.T) {
	content := viewerHTMLContent()

	requireViewerHTMLMarkers(t, content, "grouped navigation",
		"sidebar-group-header",
		"function renderSidebarGroup",
		"group:plan",
		"group:architecture",
		"group:product",
		"function buildNavigationFolderBodyHtml",
		"data-folder-path=\"${escapeHtml(folder.path)}\"",
		"data-select-key=\"${escapeHtml(folderKey)}\"",
		"is-unavailable",
		"function apiGetNavFolders",
		"function loadNavigationFolders",
		"/api/v1/viewer/nav-folders",
		"void loadNavigationFolders();",
	)

	renderSidebar := extractJSFunction(t, content, "function renderSidebar()")
	requireViewerHTMLMarkers(t, renderSidebar, "renderSidebar grouped-navigation contract",
		"renderSidebarGroup('group:plan', 'Plan'",
		"renderSidebarGroup('group:architecture', 'Architecture'",
		"renderSidebarGroup('group:product', 'Product'",
		"renderSidebarSection('docs', 'Docs'",
	)
	assertGroupedNavOrderAndFallback(t, content, renderSidebar)
}

func assertGroupedNavOrderAndFallback(t *testing.T, content, renderSidebar string) {
	t.Helper()
	if strings.Index(renderSidebar, "renderSidebarGroup('group:plan', 'Plan'") > strings.Index(renderSidebar, "renderSidebarSection('docs', 'Docs'") {
		t.Error("Plan group must render before the standalone Docs section")
	}
	loadProjectData := extractJSFunction(t, content, "async function loadProjectData()")
	if strings.Index(loadProjectData, "void loadNavigationFolders();") > strings.Index(loadProjectData, "apiGetHierarchy") {
		t.Error("navigation folders must start loading before the hierarchy request")
	}
	loadNavigationFolders := extractJSFunction(t, content, "async function loadNavigationFolders()")
	if !strings.Contains(loadNavigationFolders, "navigationFolders = folders || BUILTIN_NAVIGATION_FOLDERS.slice();") {
		t.Error("navigation-folder fallback must retain built-in groups when the API is unavailable")
	}
	areAll := extractJSFunction(t, content, "function areAllSidebarSectionsExpanded")
	setAll := extractJSFunction(t, content, "function setAllSidebarSectionsExpanded")
	if !strings.Contains(areAll, "sidebarSectionIDs()") || !strings.Contains(setAll, "sidebarSectionIDs()") || !strings.Contains(content, "function navigationFolderSectionIDs()") {
		t.Error("toggle-all must include dynamic navigation-folder groups")
	}
}

// UAT-E27-F16-003: every rendered persistent section must participate in the
// toggle-all state set, and configured-folder group ids must not share the
// built-in group namespace. These assertions protect the complete state-key
// surface rather than only the two UAT examples.
func TestViewerHTMLGroupedNavigationStateKeys_TCE27F16(t *testing.T) {
	content := viewerHTMLContent()
	for _, sectionID := range []string{
		"tags", "epics", "bugs", "change_cards", "tech_debt", "ideas", "questions", "docs",
		"group:plan", "group:architecture", "group:product",
	} {
		if !strings.Contains(content, sectionID+": true") && !strings.Contains(content, "'"+sectionID+"': true") {
			t.Errorf("toggle-all state defaults omit rendered section %q", sectionID)
		}
	}

	groupID := extractJSFunction(t, content, "function navigationFolderGroupID")
	if !strings.Contains(groupID, "group:folder:") {
		t.Error("configured-folder groups must use a namespace distinct from built-in groups")
	}
	for _, functionName := range []string{"function navigationFolderSectionIDs", "function renderSidebar()"} {
		body := extractJSFunction(t, content, functionName)
		if !strings.Contains(body, "navigationFolderGroupID(folder)") {
			t.Errorf("%s must use the configured-folder group-id helper", functionName)
		}
	}
}

// TestViewerHTMLMutationControls verifies that the embedded viewer renders the
// entity mutation disclosure and references the viewer-only mutation routes.
// TC-F01-007.
func TestViewerHTMLMutationControls(t *testing.T) {
	content := viewerHTMLContent()

	required := []string{
		"renderMutationControls(entity)",
		"renderNoteControls(entity)",
		"renderRelationshipControls(entity)",
		"entity-mutation-panel",
		"entity-note-panel",
		"entity-relationship-panel",
		"entity-mutation-patch-form",
		"entity-mutation-transition-form",
		"mutation-transition-buttons",
		"apiCreateViewerNote",
		"apiCreateViewerRelationship",
		"apiDeleteViewerRelationship",
		"api/v1/viewer/epics/",
		"api/v1/viewer/features/",
		"api/v1/viewer/tasks/",
		"target_status",
		"business_value",
		"execution_order",
		"agent_type",
		"clear_size",
	}
	for _, marker := range required {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing mutation control marker: %q", marker)
		}
	}

	funcStart := strings.Index(content, "function renderMutationControls(entity)")
	if funcStart < 0 {
		t.Fatal("viewer.html missing renderMutationControls(entity) function")
	}
	funcBody := content[funcStart:]
	funcEnd := strings.Index(funcBody[1:], "\nfunction ")
	if funcEnd > 0 {
		funcBody = funcBody[:funcEnd+1]
	}

	for _, marker := range []string{"case 'epic'", "case 'feature'", "case 'task'"} {
		if !strings.Contains(funcBody, marker) {
			t.Errorf("viewer.html renderMutationControls missing scoped case marker: %q", marker)
		}
	}
	for _, marker := range []string{"case 'bug'", "case 'change_card'", "case 'idea'"} {
		if strings.Contains(funcBody, marker) {
			t.Errorf("viewer.html renderMutationControls must not expose flat entity type marker: %q", marker)
		}
	}
}

// TC-302 / UAT-001: Question is a valid source for the directed
// question_blocks relationship. The embedded client must expose that source,
// send requests to the registered Question route, and keep the specialized
// relationship type out of non-Question forms.
func TestViewerHTMLQuestionBlockingRelationshipTransport_TC302(t *testing.T) {
	content := viewerHTMLContent()

	for _, marker := range []string{
		"case 'question':\n      url = `/api/v1/viewer/questions/${encodeURIComponent(key)}/relationships`;",
		"['epic', 'feature', 'task', 'question'].includes(entity.type)",
		"function relationshipTypeOptions(entityType, value)",
		"entityType === 'question'",
		"{ value: 'question_blocks', label: 'Question Blocks' }",
	} {
		if !strings.Contains(content, marker) {
			t.Errorf("Question relationship transport missing marker: %q", marker)
		}
	}

	createBody := extractJSFunction(t, content, "async function apiCreateViewerRelationship")
	deleteBody := extractJSFunction(t, content, "async function apiDeleteViewerRelationship")
	for _, body := range []string{createBody, deleteBody} {
		if !strings.Contains(body, "case 'question':") || !strings.Contains(body, "/api/v1/viewer/questions/") {
			t.Error("Question relationship request does not use the registered viewer route")
		}
	}

	nonQuestionOptions := extractJSFunction(t, content, "function relationshipTypeOptions")
	if !strings.Contains(nonQuestionOptions, "entityType === 'question'") {
		t.Error("Question Blocks option must remain source-aware")
	}
}

// TC-302 / UAT-001: the Question relationship form must be reachable from a
// real Viewer entity source. Questions are a flat hierarchy section, just as
// Bugs and Change Cards are, so selection must resolve Q001 before mutation
// controls are rendered.
func TestViewerHTMLQuestionRelationshipSelectionSource_TC302(t *testing.T) {
	content := viewerHTMLContent()

	findEntity := extractJSFunction(t, content, "function findEntityByKey")
	if !strings.Contains(findEntity, "['question',    hierarchyData.questions]") {
		t.Error("findEntityByKey must search hierarchyData.questions for Question selection")
	}

	renderSidebar := extractJSFunction(t, content, "function renderSidebar()")
	for _, marker := range []string{
		"hierarchyData?.questions",
		"renderSidebarSection('questions', 'Questions'",
		"buildFlatSectionBodyHtml(questions, 'question')",
	} {
		if !strings.Contains(renderSidebar, marker) {
			t.Errorf("Question selection source missing marker: %q", marker)
		}
	}

	entityView := extractJSFunction(t, content, "function renderEntityView")
	if !strings.Contains(entityView, "entity.type === 'question'") {
		t.Error("Question detail selection must use the simple-entity path so its relationship form is rendered")
	}
}

// F02 terminal states must honor the existing Show all items control just as
// the other hierarchy flat sections do. Execute the embedded filter and
// renderer rather than asserting the status-map source markers: this catches
// inverted show-all polarity and a terminal state skipped by the real loop.
func TestViewerHTMLQuestionTerminalVisibilityBehavior(t *testing.T) {
	content := viewerHTMLContent()

	terminalStart := strings.Index(content, "const TERMINAL_STATUSES")
	terminalEnd := strings.Index(content[terminalStart:], "/** Prefix for synthetic folder keys")
	if terminalStart < 0 || terminalEnd < 0 {
		t.Fatal("viewer.html missing terminal-status inventory source")
	}
	terminalSource := content[terminalStart : terminalStart+terminalEnd]
	fnSource := terminalSource + "\n" + extractJSFunction(t, content, "function buildFlatSectionBodyHtml")

	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is required for viewer terminal visibility behavior test: %v", err)
	}

	script := fnSource + `
function escapeHtml(value) { return String(value); }
function buildStatusDotHtml() { return ''; }
function buildSizeBadgeHtml() { return ''; }
let selectedKey = null;
let showCompleted = false;
const state = { get selectedKey() { return selectedKey; }, get showCompleted() { return showCompleted; } };
const questions = [
  { key: 'Q-open', title: 'Open', status: 'open' },
  { key: 'Q-resolved', title: 'Resolved', status: 'resolved' },
  { key: 'Q-withdrawn', title: 'Withdrawn', status: 'withdrawn' },
  { key: 'Q-superseded', title: 'Superseded', status: 'superseded' },
];

showCompleted = false;
const hidden = buildFlatSectionBodyHtml(questions, 'question');
if (!hidden.includes('Q-open')) throw new Error('open Question was hidden with Show all items off');
for (const key of ['Q-resolved', 'Q-withdrawn', 'Q-superseded']) {
  if (hidden.includes(key)) throw new Error(key + ' was visible with Show all items off');
}

showCompleted = true;
const shown = buildFlatSectionBodyHtml(questions, 'question');
for (const key of ['Q-open', 'Q-resolved', 'Q-withdrawn', 'Q-superseded']) {
  if (!shown.includes(key)) throw new Error(key + ' was hidden with Show all items on');
}
`

	cmd := exec.Command(nodePath, "-e", script)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node-based Question terminal visibility behavior test failed: %v\n%s", err, output)
	}
}

// TestViewerHTMLIsComplete verifies that viewer.html is valid UTF-8, contains
// required closing tags, and meets the minimum size threshold (~30KB).
// TC-SMOKE-03.
func TestViewerHTMLIsComplete(t *testing.T) {
	content := viewerHTMLContent()

	// Must be valid UTF-8
	if !utf8.ValidString(content) {
		t.Fatal("viewer.html is not valid UTF-8")
	}

	// Must have closing tags — not truncated
	if !strings.Contains(content, "</html>") {
		t.Fatal("viewer.html is missing </html> closing tag — file may be truncated")
	}
	if !strings.Contains(content, "</script>") {
		t.Fatal("viewer.html is missing </script> closing tag — file may be truncated")
	}

	// Minimum size check (should grow to ~2300 LOC ≈ 50KB+ when complete;
	// after Task 2 the file exceeds 30KB).
	if len(content) < 30000 {
		t.Errorf("viewer.html is suspiciously small (%d bytes) — expected at least 30000 bytes", len(content))
	}
}

// TestViewerHTMLAPIClientSection verifies that all 7 API fetch wrapper
// functions are present in the embedded file.
// Covers Task 2 requirement: 7 async fetch wrappers.
func TestViewerHTMLAPIClientSection(t *testing.T) {
	content := viewerHTMLContent()

	apiFunctions := []string{
		"apiGetWorkflowMeta",
		"apiGetHierarchy",
		"apiGetSummary",
		"apiGetRecentActivity",
		"apiGetFile",
		"apiGetHistory",
		"apiGetFeatureTasks",
	}
	for _, fn := range apiFunctions {
		if !strings.Contains(content, fn) {
			t.Errorf("viewer.html missing API function: %q", fn)
		}
	}

	// Section label must be present
	if !strings.Contains(content, "=== API CLIENT ===") {
		t.Error("viewer.html missing '=== API CLIENT ===' section label")
	}
}

// TestViewerHTMLLoadHelpers verifies that the UI feedback helpers added in
// Task 2 are present in the embedded file.
func TestViewerHTMLLoadHelpers(t *testing.T) {
	content := viewerHTMLContent()

	helpers := []string{
		"showError",
		"showLoading",
		"hideLoading",
		"loadProjectData",
	}
	for _, fn := range helpers {
		if !strings.Contains(content, fn) {
			t.Errorf("viewer.html missing helper function: %q", fn)
		}
	}
}

// TestViewerHTMLSprintModeMarkers verifies that the Sprint mode shell,
// subview controls, and drawer/jump-back hooks are present in the embedded file.
func TestViewerHTMLSprintModeMarkers(t *testing.T) {
	content := viewerHTMLContent()

	required := []string{
		`id="header-sprint-btn"`,
		"case 'sprint'",
		"sprintViewTab",
		"renderSprintModeControls",
		"renderSprintDetailDrawer",
		"selectSprintItem",
		"Back to Sprint",
		"Open Entity View",
		"Upcoming Sprint",
		"Archived Sprints",
		"sprint-plan-status-filter",
		"sprint-plan-stage-btn",
		"applySprintPlanFilters",
		"sprintPlanSelection",
		"fetchSprintPlan",
		"fetchSprintReport",
		"apiGetRelatedDocs",
	}
	for _, marker := range required {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing Sprint mode marker: %q", marker)
		}
	}
}

// TestViewerHTMLSprintTreeAndReportMarkers verifies that the sprint tree,
// report surface, and guardrail-oriented hooks stay embedded in the single file.
func TestViewerHTMLSprintTreeAndReportMarkers(t *testing.T) {
	content := viewerHTMLContent()

	required := []string{
		"toggleSprintTreeNode",
		"renderSprintReport",
		"fetchSprintReport",
		"Stage selected",
		"Remove selected",
		"Mark ready",
		"popstate",
		"Escape",
	}
	for _, marker := range required {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing sprint tree/report marker: %q", marker)
		}
	}
}
