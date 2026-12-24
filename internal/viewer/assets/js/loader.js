'use strict';
import { STATUS_COLORS, TAB_DISPLAY_NAMES, escapeHtml, normalizeToHex } from './utils.js';
import { BUILTIN_NAVIGATION_FOLDERS, actions, hideLoading, showError, showLoading, showToast, state } from './state.js';
import { apiGetFeatureTasks, apiGetHierarchy, apiGetNavFolders, apiGetRecentActivity, apiGetSummary, apiGetTags, apiGetWorkflowMeta } from './api-core.js';

// ============================================================
// SECTION: E28-F06 Tag Chip & Filter Helpers
// ============================================================

/**
 * Loads the tag vocabulary from GET /api/v1/viewer/tags.
 * Caches in module-scoped `vocabulary` array.
 * Called once from loadProjectData() on viewer boot (REQ-F-017, AC-T2).
 * Non-blocking — failure leaves vocabulary empty; filter control renders
 * the empty state.
 */
async function loadVocabulary() {
  state.vocabulary = await apiGetTags();
}

/**
 * Renders tag chips for a given entity's tags array.
 * Returns an HTML string with .tag-chip elements, or null when tags is empty.
 * Callers must check for null before appending (AC-T2: do not append null).
 * @param {Object} entity - entity object with an optional `tags` array
 * @returns {string|null} HTML string or null when no tags
 */
function renderTagChipsHtml(entity) {
  const tags = Array.isArray(entity && entity.tags) ? entity.tags : [];
  if (tags.length === 0) return null;
  const chips = tags.map(t => `<span class="tag-chip">${escapeHtml(t)}</span>`).join('');
  return `<div class="entity-tags-row">${chips}</div>`;
}

/**
 * Applies the tag filter: re-fetches the hierarchy with the current
 * activeTagFilter selection and updates treeData/hierarchyData.
 * Called when the user clicks a chip in the filter control.
 * Rebuilds the sidebar and (if on dashboard) re-renders the main pane.
 *
 * REQ-F-017 / AC-12: the filter must apply to BOTH the hierarchy AND the
 * `features/{key}/tasks` list view. When the user is currently viewing a
 * feature's Overview (whose Tasks table reads from the in-memory hierarchy
 * `feature.tasks` array), we additionally refetch the feature-tasks endpoint
 * with the same `?tag=` params and replace the feature's tasks array so the
 * UAT-T-E28-F06-007 regression — chip toggle not refetching feature tasks —
 * cannot recur.
 *
 * @param {string[]} selectedTags - tags to filter by (AC-T3: repeated ?tag= params)
 */
async function applyTagFilter(selectedTags) {
  const tagsArg = selectedTags.length > 0 ? selectedTags : undefined;
  let hierarchy;
  try {
    hierarchy = await apiGetHierarchy(tagsArg, state.showCompleted);
  } catch (err) {
    showToast('Failed to apply tag filter', 'error');
    return;
  }
  state.hierarchyData = hierarchy;
  state.treeData = Array.isArray(hierarchy?.epics) ? hierarchy.epics : [];

  // REQ-F-017 / AC-12: also refetch the feature-tasks list when a feature is
  // currently in view, so the `features/{key}/tasks` endpoint is exercised
  // with the active tag filter (AC-T3: repeated ?tag= params).
  if (state.appState === 'entity_view' && state.selectedKey) {
    const entity = actions.findEntityByKey(state.selectedKey);
    if (entity && entity.type === 'feature') {
      const tasks = await apiGetFeatureTasks(state.selectedKey, tagsArg);
      if (Array.isArray(tasks)) {
        // Patch the in-memory feature's tasks so renderTasksTableSection picks
        // up the filtered list. Walk treeData to find the matching feature.
        for (const epic of state.treeData) {
          const features = Array.isArray(epic.features) ? epic.features : [];
          for (const feature of features) {
            if (feature.key === state.selectedKey) {
              feature.tasks = tasks;
              break;
            }
          }
        }
      }
    }
  }

  actions.render();
}

/**
 * Renders the tag filter control into the sidebar.
 * Populates chips from the cached `vocabulary` array.
 * Selected chips are toggled in `activeTagFilter` and trigger a hierarchy
 * re-fetch via applyTagFilter() (REQ-F-017, AC-12).
 * No "add tag" control is rendered — read-only per AC-T5/AC-13/REQ-F-018.
 * @returns {string} HTML string for the tag filter section
 */
function buildTagFilterControlHtml() {
  if (state.vocabulary.length === 0) {
    return `<div class="tag-filter-chips"><span class="chip-empty">No tags registered yet</span></div>`;
  }
  const chips = state.vocabulary.map(name => {
    const sel = state.activeTagFilter.has(name) ? ' selected' : '';
    return `<span class="chip${sel}" data-tag-filter-chip="${escapeHtml(name)}">${escapeHtml(name)}</span>`;
  }).join('');
  return `<div class="tag-filter-chips">${chips}</div>`;
}

// ============================================================
// SECTION: Initial Data Load Sequence
// ============================================================

/**
 * Performs the full initial data load sequence when "Pick Folder" is clicked.
 *
 * Load order:
 * 1. Show loading state
 * 2. Fetch workflow-meta (non-blocking — uses STATUS_COLORS as fallback)
 * 2b. Fetch tag vocabulary (non-blocking — E28-F06 REQ-F-017, AC-12)
 * 3. Fetch hierarchy (blocking — failure stays on Pick Folder + shows error)
 * 4. Seed expandedEpics with all epic keys from hierarchy
 * 5. Fetch summary + recent-activity in parallel
 * 6. Transition to dashboard state
 *
 * Partial failure (summary/activity): proceeds to dashboard; affected
 * sections show inline "Failed to load" markers via null cache values.
 */
async function loadProjectData() {
  showLoading();

  // Navigation folders decorate the sidebar only. Start the request without
  // awaiting it so hierarchy remains the sole blocking dashboard dependency.
  void loadNavigationFolders();

  // Step 2: workflow-meta (non-blocking)
  try {
    const meta = await apiGetWorkflowMeta();
    if (meta && meta.levels && typeof meta.levels === 'object') {
      state.workflowMeta = meta;
      // Supplement STATUS_COLORS: add statuses from meta not already known
      for (const level of Object.values(meta.levels)) {
        const statuses = Array.isArray(level && level.statuses) ? level.statuses : [];
        for (const info of statuses) {
          if (info && info.name && !(info.name in STATUS_COLORS)) {
            STATUS_COLORS[info.name] = normalizeToHex(info.color);
          }
        }
      }
    }
  } catch {
    // workflow-meta failure is non-fatal; STATUS_COLORS is the fallback
  }

  // Step 2b: tag vocabulary (non-blocking — E28-F06; empty vocabulary is fine)
  await loadVocabulary();

  // Step 3: hierarchy (blocking — critical)
  let hierarchy;
  try {
    hierarchy = await apiGetHierarchy(undefined, state.showCompleted);
  } catch (err) {
    hideLoading();
    showError('Failed to load project hierarchy. Please check the server and try again.');
    // Remain on Pick Folder screen — do NOT transition
    return;
  }

  // Step 4: set treeData + hierarchyData; on initial load start fully collapsed
  state.hierarchyData = hierarchy;
  state.treeData = Array.isArray(hierarchy?.epics) ? hierarchy.epics : [];
  state.projectName = hierarchy?.project_name || '';
  updateHeaderProjectName();
  state.sprintOverviewData = null;
  state.sprintOverviewLoading = false;
  state.sprintOverviewLoaded = false;
  state.sprintOverviewError = null;
  state.sprintPlanData = null;
  state.sprintPlanLoading = false;
  state.sprintPlanLoaded = false;
  state.sprintPlanError = null;
  state.sprintReportData = null;
  state.sprintReportLoading = false;
  state.sprintReportLoaded = false;
  state.sprintReportError = null;
  state.sprintTreeExpandedScopes = new Set(['active']);
  state.sprintPlanFilters = { status: '', agent: '', assignment: '' };
  state.sprintPlanSelection = new Set();
  state.sprintSelectedKey = null;
  state.cameFromSprint = false;
  state.folderFilesCache.clear();
  if (state.appState === 'pick_folder') {
    // First load: start fully collapsed — epics expand on first user interaction
    state.expandedEpics = new Set();
    state.expandedFeatures = new Set();
  }
  // Refresh: preserve existing expansion state (don't auto-expand new epics)

  // Step 5: summary + recent-activity in parallel (non-blocking)
  const [summary, activity] = await Promise.all([
    apiGetSummary(),
    apiGetRecentActivity(25),
  ]);

  // Step 6: update caches (null = failed to load; renders handle gracefully)
  state.summaryData    = summary;   // null if failed
  state.recentActivity = Array.isArray(activity?.records) ? activity.records : [];

  hideLoading();

  // Transition to dashboard (default state before URL-param restore)
  state.appState = 'dashboard';
  history.replaceState({ appState: state.appState, selectedKey: null, entityViewTab: 'overview', sprintViewTab: state.sprintViewTab, sprintSelectedKey: null, cameFromSprint: false }, '');
  actions.render();

  // Restore entity + tab from URL query params on initial load so bookmarks
  // and page refreshes return to the correct view (T-E27-F09-012).
  const urlParams = new URLSearchParams(location.search);
  const urlEntity = urlParams.get('entity');
  const urlTab    = urlParams.get('tab');
  if (urlEntity) {
    // Navigate to the entity; then set the requested tab if valid.
    actions.navigateToEntity(urlEntity);
    if (urlTab && TAB_DISPLAY_NAMES.hasOwnProperty(urlTab)) {
      state.entityViewTab = urlTab;
    }
    // Replace (not push) so the initial URL doesn't create a spurious history entry.
    const url = new URL(window.location.href);
    url.searchParams.set('entity', urlEntity);
    url.searchParams.set('tab', state.entityViewTab || 'overview');
    history.replaceState({ appState: state.appState, selectedKey: state.selectedKey, entityViewTab: state.entityViewTab, sprintViewTab: state.sprintViewTab, sprintSelectedKey: state.sprintSelectedKey, cameFromSprint: state.cameFromSprint }, '', url);
    actions.render();
  }
}

async function loadNavigationFolders() {
  const folders = await apiGetNavFolders();
  state.navigationFolders = folders || BUILTIN_NAVIGATION_FOLDERS.slice();
  if (state.appState !== 'pick_folder') {
    actions.renderSidebar();
  }
}

function updateHeaderProjectName() {
  const btn = document.getElementById('header-dashboard-btn');
  if (!btn) return;
  if (state.projectName) {
    btn.textContent = state.projectName;
  } else {
    btn.textContent = 'Dashboard';
  }
}

function updateHeaderModeButtons() {
  const sprintBtn = document.getElementById('header-sprint-btn');
  if (sprintBtn) {
    sprintBtn.classList.toggle('is-active', state.appState === 'sprint');
  }
}

function isValidSprintViewTab(tab) {
  return tab === 'overview' || tab === 'plan' || tab === 'report';
}

export { applyTagFilter, buildTagFilterControlHtml, isValidSprintViewTab, loadNavigationFolders, loadProjectData, loadVocabulary, renderTagChipsHtml, updateHeaderModeButtons, updateHeaderProjectName };
