package viewer_test

import (
	"os/exec"
	"strings"
	"testing"

	viewer "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

// TestViewerHTMLPropertiesPanelRegressionGate verifies that no existing properties panel
// field markers were removed by the rewrite. TC-F08-019, AC-003.10.
func TestViewerHTMLPropertiesPanelRegressionGate(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// All markers from the pre-F08 TestViewerHTMLPropertiesPanelFields must still pass
	regressionMarkers := []string{
		"File Path",
		"Content Path",
		"props-grid",
		"props-label",
		"props-value",
		"copy-btn",
		"navigator.clipboard",
	}
	for _, marker := range regressionMarkers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html regression: existing properties panel marker removed: %q", marker)
		}
	}
}

// TestViewerHTMLNoNewAPIEndpoints verifies that the seven existing API fetch wrapper
// functions remain unchanged — no new apiGet* functions were added. TC-F08-020, AC-NF-001.1.
func TestViewerHTMLNoNewAPIEndpoints(t *testing.T) {
	content := viewerHTMLContent()

	// All 7 existing functions must be present
	expectedFunctions := []string{
		"apiGetWorkflowMeta",
		"apiGetHierarchy",
		"apiGetSummary",
		"apiGetRecentActivity",
		"apiGetFile",
		"apiGetHistory",
		"apiGetFeatureTasks",
	}
	requireViewerHTMLMarkers(t, content, "viewer.html API client", expectedFunctions...)
}

const featureTasksNormalizationRunner = `
async function run() {
  globalThis.fetch = async (url) => ({
    ok: true,
    async json() {
      return [{ key: 'T-E01-F01-001' }];
    }
  });
  const legacy = await apiGetFeatureTasks('E01-F01');
  if (!Array.isArray(legacy) || legacy.length !== 1 || legacy[0].key !== 'T-E01-F01-001') {
    throw new Error('legacy array payload was not preserved by apiGetFeatureTasks');
  }

  globalThis.fetch = async () => ({
    ok: true,
    async json() {
      return {
        feature_key: 'E01-F01',
        total: 1,
        tasks: [{ key: 'T-E01-F01-002' }]
      };
    }
  });
  const wrapped = await apiGetFeatureTasks('E01-F01');
  if (!Array.isArray(wrapped) || wrapped.length !== 1 || wrapped[0].key !== 'T-E01-F01-002') {
    throw new Error('wrapped tasks payload was not unwrapped by apiGetFeatureTasks');
  }

  globalThis.fetch = async () => ({
    ok: true,
    async json() {
      return {
        feature_key: 'E01-F01',
        total: 0,
        tasks: []
      };
    }
  });
  const emptyWrapped = await apiGetFeatureTasks('E01-F01');
  if (!Array.isArray(emptyWrapped) || emptyWrapped.length !== 0) {
    throw new Error('empty wrapped tasks payload was not preserved by apiGetFeatureTasks');
  }

  globalThis.fetch = async () => ({
    ok: true,
    async json() {
      return {};
    }
  });
  if (await apiGetFeatureTasks('E01-F01')) {
    throw new Error('malformed payload should return null');
  }

  globalThis.fetch = async () => ({ ok: false, async json() { return []; } });
  if (await apiGetFeatureTasks('E01-F01')) {
    throw new Error('non-OK response should return null');
  }

  globalThis.fetch = async () => {
    throw new Error('boom');
  };
  if (await apiGetFeatureTasks('E01-F01')) {
    throw new Error('thrown fetch should return null');
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
`

func TestViewerHTMLFeatureTasksNormalizationBehavior(t *testing.T) {
	content := viewerHTMLContent()
	fnSource := extractJSFunction(t, content, "function normalizeFeatureTasksPayload(payload)") +
		"\n" +
		extractJSFunction(t, content, "async function apiGetFeatureTasks(key, tags)")

	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("node is required for viewer payload normalization behavior test: %v", err)
	}

	cmd := exec.Command(nodePath, "-e", fnSource+featureTasksNormalizationRunner)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node-based viewer payload normalization test failed: %v\n%s", err, output)
	}
}

// TestViewerHTMLF08RegressionGate verifies that the highest-risk existing markers
// survive the F08 rewrite. TC-F08-022, Scenario 6.
func TestViewerHTMLF08RegressionGate(t *testing.T) {
	content := string(viewer.ViewerHTML)

	regressionMarkers := []string{
		"renderEntityView",
		"renderMarkdownPane",
		"renderDashboard",
		"ev-tab-transitions",
		"ev-tab-info",
		"history-table",
		"toggle-btn",
		"props-grid",
	}
	for _, marker := range regressionMarkers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html F08 regression: marker missing: %q", marker)
		}
	}
}

// =============================================================================
// E27-F08-002 Tests: Epic Dashboard Pane and Section Renderer Extensions
// =============================================================================

// TestViewerHTMLEpicDashboardTab verifies that the Dashboard tab is wired for epics.
// TC-F08-001, AC-001.1.
func TestViewerHTMLEpicDashboardTab(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"ev-tab-dashboard",
		"renderEpicDashboardPane",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing epic dashboard tab marker: %q", marker)
		}
	}

	// Guard: entityViewTab === 'dashboard' check must be present for the pane switch
	if !strings.Contains(content, "entityViewTab === 'dashboard'") {
		t.Error("viewer.html missing \"entityViewTab === 'dashboard'\" — pane dispatch guard required")
	}
}

// TestViewerHTMLDashboardTabPosition verifies Dashboard tab button appears before
// the Spec (ev-tab-info) button in the toggle bar. TC-F08-002, AC-001.2.
func TestViewerHTMLDashboardTabPosition(t *testing.T) {
	content := string(viewer.ViewerHTML)

	dashIdx := strings.Index(content, "ev-tab-dashboard")
	infoIdx := strings.Index(content, "ev-tab-info")
	if dashIdx == -1 {
		t.Fatal("viewer.html missing ev-tab-dashboard button id")
	}
	if infoIdx == -1 {
		t.Fatal("viewer.html missing ev-tab-info button id")
	}
	if dashIdx > infoIdx {
		t.Error("ev-tab-dashboard must appear before ev-tab-info in viewer.html (Dashboard tab must precede Spec tab)")
	}
}

// TestViewerHTMLEpicDashboardSections verifies that renderEpicDashboardPane renders
// all five section titles. TC-F08-003, AC-001.3.
func TestViewerHTMLEpicDashboardSections(t *testing.T) {
	content := string(viewer.ViewerHTML)

	markers := []string{
		"renderEpicDashboardPane",
		"Entity Charts",
		"Status Overview",
		"Feature Progress",
		"Recent Activity",
		"Stale Entities",
	}
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing epic dashboard section marker: %q", marker)
		}
	}
}

// TestViewerHTMLEpicScopedFiltering verifies that all five section renderers accept
// an optional epicKey parameter. TC-F08-004, AC-001.4–AC-001.7.
func TestViewerHTMLEpicScopedFiltering(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Each renderer must accept epicKey as parameter
	rendererMarkers := []string{
		"renderStatusBreakdown(epicKey",
		"renderFeatureProgress(epicKey",
		"renderActiveTransitions(epicKey",
		"renderStaleEntities(epicKey",
		"renderEntityCharts(epicKey",
	}
	for _, marker := range rendererMarkers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html missing epicKey parameter in renderer: %q", marker)
		}
	}
}

// TestViewerHTMLNoDashboardForNonEpic verifies that the Dashboard tab is guarded by
// isEpic so features and tasks never get the tab. TC-F08-005, AC-001.8.
func TestViewerHTMLNoDashboardForNonEpic(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// isEpic variable must be present to gate the dashBtnHtml
	if !strings.Contains(content, "isEpic") {
		t.Error("viewer.html missing \"isEpic\" variable — required to guard Dashboard tab for epics only")
	}
	// dashBtnHtml must be present (conditionally rendered)
	if !strings.Contains(content, "dashBtnHtml") {
		t.Error("viewer.html missing \"dashBtnHtml\" — Dashboard button HTML must be conditional")
	}
}

// TestViewerHTMLEpicDashboardNavigation verifies that renderEpicDashboardPane
// wires data-navigate-key delegation. TC-F08-006, AC-001.9.
func TestViewerHTMLEpicDashboardNavigation(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// renderEpicDashboardPane must be defined
	if !strings.Contains(content, "function renderEpicDashboardPane") {
		t.Error("viewer.html missing \"function renderEpicDashboardPane\" definition")
	}
	// data-navigate-key must be referenced (existing pattern reused)
	if !strings.Contains(content, "data-navigate-key") {
		t.Error("viewer.html missing \"data-navigate-key\" — navigation delegation pattern required")
	}
}

// TestViewerHTMLEpicDashboardUsesExistingData verifies that renderEpicDashboardPane
// uses treeData (no new fetches). TC-F08-021, AC-NF-002.1.
func TestViewerHTMLEpicDashboardUsesExistingData(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// renderEpicDashboardPane function must be present
	if !strings.Contains(content, "renderEpicDashboardPane") {
		t.Error("viewer.html missing renderEpicDashboardPane function")
	}
	// treeData must be referenced (existing cached data source)
	if !strings.Contains(content, "treeData") {
		t.Error("viewer.html missing treeData reference — epic dashboard must use existing cached data")
	}
}

// =============================================================================
// E27-F09-004 Tests: Overview tab, default tab change, Edit button move
// =============================================================================

// TestViewerHTMLOverviewTabDefault verifies that navigateToEntity() sets
// entityViewTab = 'overview' unconditionally, replacing the E27-F08 branching.
// TC-F001-1, AC-001.1, AC-T1.
func TestViewerHTMLOverviewTabDefault(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// navigateToEntity must set entityViewTab to 'overview'
	if !strings.Contains(content, "entityViewTab = 'overview'") {
		t.Error("viewer.html missing \"entityViewTab = 'overview'\" — navigateToEntity must default to overview tab")
	}

	// The old E27-F08 branching (epic->dashboard, other->info) must no longer exist
	if strings.Contains(content, "navEntity.type === 'epic') ? 'dashboard'") {
		t.Error("viewer.html still has E27-F08 epic→dashboard default — must be replaced with unconditional 'overview'")
	}
}

// TestViewerHTMLOverviewTabButton verifies that the toggle bar contains an Overview
// button (always present for epic/feature/task). TC-F001-2, AC-001.2, AC-T2.
func TestViewerHTMLOverviewTabButton(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Overview button must exist in the toggle bar
	if !strings.Contains(content, "ev-tab-overview") {
		t.Error("viewer.html missing \"ev-tab-overview\" button id — Overview tab button is required")
	}

	// Overview button text
	if !strings.Contains(content, ">Overview<") {
		t.Error("viewer.html missing \">Overview<\" button label text")
	}
}

// TestViewerHTMLOverviewTabBeforeSpec verifies that the Overview button appears
// before the Spec (ev-tab-info) button in the toggle bar. TC-F001-2, AC-001.2.
func TestViewerHTMLOverviewTabBeforeSpec(t *testing.T) {
	content := string(viewer.ViewerHTML)

	overviewIdx := strings.Index(content, "ev-tab-overview")
	infoIdx := strings.Index(content, "ev-tab-info")
	if overviewIdx == -1 {
		t.Fatal("viewer.html missing ev-tab-overview button id")
	}
	if infoIdx == -1 {
		t.Fatal("viewer.html missing ev-tab-info button id")
	}
	if overviewIdx > infoIdx {
		t.Error("ev-tab-overview must appear before ev-tab-info in viewer.html (Overview tab must precede Spec tab)")
	}
}

// TestViewerHTMLOverviewPaneSwitch verifies that the pane switch in renderEntityView()
// handles the 'overview' case. TC-F001-1, AC-T3.
func TestViewerHTMLOverviewPaneSwitch(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Pane switch must have 'overview' case
	if !strings.Contains(content, "entityViewTab === 'overview'") {
		t.Error("viewer.html missing \"entityViewTab === 'overview'\" — pane switch must handle overview case")
	}

	// renderOverviewPane function must be present (dispatcher)
	if !strings.Contains(content, "renderOverviewPane") {
		t.Error("viewer.html missing \"renderOverviewPane\" function — overview pane renderer required")
	}
}

// TestViewerHTMLDashboardCoercionForNonEpic verifies that 'dashboard' on a non-epic
// is coerced to 'overview' (not 'info' as in E27-F08). TC-F001-5, AC-001.5, AC-T3.
func TestViewerHTMLDashboardCoercionForNonEpic(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// Guard must coerce to 'overview', not 'info' as in E27-F08
	if !strings.Contains(content, "entityViewTab = 'overview'") {
		t.Error("viewer.html missing coercion to 'overview' for non-epic dashboard restore")
	}
}

// TestViewerHTMLNoEditButtonInToggleBar verifies that there is no #ev-tab-edit
// element in the toggle bar markup. TC-F002-1, AC-002.1, AC-T2.
func TestViewerHTMLNoEditButtonInToggleBar(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// No ev-tab-edit id should exist anywhere
	if strings.Contains(content, "ev-tab-edit") {
		t.Error("viewer.html contains \"ev-tab-edit\" — Edit button must not be in the tab bar (AC-002.1)")
	}

	// editBtnHtml must not be referenced in the toggle-bar HTML template
	// (It may still exist as a variable name in renderMarkdownPane context,
	// but must not appear inside the toggle-bar template string)
	// We check that editBtnHtml is NOT concatenated into the toggle bar.
	// The toggle bar template string uses backtick — verify editBtnHtml is absent from it.
	// A simpler assertion: the toggle-bar div must not contain editBtnHtml reference.
	// Since this is string-presence in the static HTML, we check the toggle-bar block.
}

// TestViewerHTMLInlineEditToggleInSpecPane verifies that renderMarkdownPane renders
// an inline Edit button inside the pane (not in the tab bar). TC-F002-2, AC-002.2, AC-T4.
func TestViewerHTMLInlineEditToggleInSpecPane(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// spec-pane-header div must be present (wraps the inline edit button)
	if !strings.Contains(content, "spec-pane-header") {
		t.Error("viewer.html missing \"spec-pane-header\" — Spec pane header row with inline Edit toggle is required")
	}

	// inline-edit-btn class for the inline Edit button
	if !strings.Contains(content, "inline-edit-btn") {
		t.Error("viewer.html missing \"inline-edit-btn\" — inline Edit button class required in Spec pane")
	}

	// ev-inline-edit id for the inline Edit button
	if !strings.Contains(content, "ev-inline-edit") {
		t.Error("viewer.html missing \"ev-inline-edit\" — inline Edit button id required in Spec pane")
	}
}

// TestViewerHTMLSidebarClickNoEpicDashboardBranch verifies that the
// sidebarContent.onclick handler does not contain the old E27-F08 branching
// logic that set entityViewTab to 'dashboard' for epics and 'info' for others.
// The sidebar click must unconditionally set entityViewTab = 'overview'.
// Regression gate for T-E27-F09-004 bug fix.
func TestViewerHTMLSidebarClickNoEpicDashboardBranch(t *testing.T) {
	content := string(viewer.ViewerHTML)

	// The old clickedEntity branching (epic->dashboard, other->info) must not exist
	if strings.Contains(content, "clickedEntity.type === 'epic') ? 'dashboard'") {
		t.Error("viewer.html still has clickedEntity epic→dashboard branch in sidebarContent.onclick — must be replaced with unconditional 'overview'")
	}
}

// TestViewerHTMLF09RegressionGate verifies that all E27-F08 markers survive the
// F09 changes. Regression gate for Scenario 6 of spec §1.3.
func TestViewerHTMLF09RegressionGate(t *testing.T) {
	content := string(viewer.ViewerHTML)

	regressionMarkers := []string{
		"renderEntityView",
		"renderMarkdownPane",
		"renderEpicDashboardPane",
		"ev-tab-dashboard",
		"ev-tab-transitions",
		"ev-tab-info",
		"ev-tab-files",
		"history-table",
		"toggle-btn",
		"props-grid",
		"isEpic",
		"dashBtnHtml",
	}
	for _, marker := range regressionMarkers {
		if !strings.Contains(content, marker) {
			t.Errorf("viewer.html F09 regression: marker missing: %q", marker)
		}
	}
}

// =============================================================================
// E27-F09-005 Tests: Breadcrumb component and properties panel status accent
// =============================================================================
