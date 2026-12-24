'use strict';
import { escapeHtml } from './utils.js';

// ============================================================
// SECTION: State Machine — Variables
// ============================================================

let appState       = 'pick_folder';  // 'pick_folder' | 'dashboard' | 'sprint' | 'entity_view' | 'doc_view'
let selectedKey    = null;           // currently selected entity/doc key
let sprintViewTab  = 'overview';     // current Sprint subview
let sprintSelectedKey = null;        // selected Sprint detail drawer item
let sprintOverviewData = null;       // cached Sprint overview response
let sprintOverviewLoading = false;   // prevents duplicate fetches
let sprintOverviewLoaded = false;    // avoids retry loops on failure
let sprintOverviewError = null;      // last Sprint overview error, if any
let sprintPlanData = null;           // cached Sprint plan response
let sprintPlanLoading = false;       // prevents duplicate fetches
let sprintPlanLoaded = false;        // avoids retry loops on failure
let sprintPlanError = null;          // last Sprint plan error, if any
let sprintReportData = null;         // cached Sprint report response
let sprintReportLoading = false;     // prevents duplicate fetches
let sprintReportLoaded = false;      // avoids retry loops on failure
let sprintReportError = null;        // last Sprint report error, if any
let sprintTreeExpandedScopes = new Set(['active']); // expanded sprint tree groups
let sprintPlanFilters = { status: '', agent: '', assignment: '' };
let sprintPlanSelection = new Set();
let cameFromSprint = false;          // jump-back path from Sprint drawer → entity view
let treeData       = [];             // cached hierarchy epics array (hierarchy.epics)
let hierarchyData  = null;           // full cached /hierarchy response (includes bugs, change_cards, tech_debts, ideas)
let summaryData    = null;           // cached /summary response
let recentActivity = [];             // cached /recent-activity response
let workflowMeta   = null;           // cached /workflow-meta response
// showCompleted: when true, shows ALL items regardless of terminal status.
// User-facing label: "Show all items". Variable name kept for diff minimization.
// Previously only hid 'completed'; now hides all terminal statuses via isHiddenTerminalStatus.
// Persisted in localStorage as 'shark.viewer.showAllItems'.
// IIFE runs at declaration time (before first renderSidebar) so the stored value takes effect
// on the first paint. All localStorage access is wrapped in try/catch for privacy-mode resilience.
let showCompleted = (function() {
  try { return localStorage.getItem('shark.viewer.showAllItems') === 'true'; }
  catch (e) { return false; }
})();         // false = hide terminal-status entities when no stored value
let showAllFiles     = false;         // sidebar filter: show untracked folder files
let projectName      = '';            // project folder name for header
let expandedEpics    = new Set();    // epic keys currently expanded in sidebar
let expandedFeatures = new Set();    // feature keys currently expanded in sidebar
const SIDEBAR_SECTION_STORAGE_KEY = 'shark.viewer.sidebarSections';
const SIDEBAR_SECTION_DEFAULTS = {
  'group:plan': true,
  'group:architecture': true,
  'group:product': true,
  tags: true,
  epics: true,
  bugs: true,
  change_cards: true,
  tech_debt: true,
  ideas: true,
  questions: true,
  docs: true,
};
let sidebarSectionState = loadSidebarSectionState();
const BUILTIN_NAVIGATION_FOLDERS = [
  { id: 'architecture', label: 'Architecture', path: 'docs/architecture', source: 'builtin', exists: true },
  { id: 'product', label: 'Product', path: 'docs/product', source: 'builtin', exists: true },
];
let navigationFolders = BUILTIN_NAVIGATION_FOLDERS.slice();
const SIDEBAR_WIDTH_STORAGE_KEY = 'shark.viewer.sidebarWidth';
const SIDEBAR_WIDTH_DEFAULT = 320;
const SIDEBAR_WIDTH_MIN = 240;
const SIDEBAR_WIDTH_MAX = 720;

// ── E28-F06 tag state ──
let vocabulary       = [];           // cached tag vocabulary from GET /api/v1/viewer/tags
let activeTagFilter  = new Set();    // currently selected tag names for hierarchy filter

function loadSidebarSectionState() {
  try {
    const raw = localStorage.getItem(SIDEBAR_SECTION_STORAGE_KEY);
    if (!raw) return Object.assign({}, SIDEBAR_SECTION_DEFAULTS);
    const parsed = JSON.parse(raw);
    return Object.assign({}, SIDEBAR_SECTION_DEFAULTS, parsed && typeof parsed === 'object' ? parsed : {});
  } catch (e) {
    return Object.assign({}, SIDEBAR_SECTION_DEFAULTS);
  }
}

function persistSidebarSectionState() {
  try {
    localStorage.setItem(SIDEBAR_SECTION_STORAGE_KEY, JSON.stringify(state.sidebarSectionState));
  } catch (e) {}
}

function isSidebarSectionExpanded(sectionId) {
  if (!sectionId) return true;
  return state.sidebarSectionState[sectionId] !== false;
}

function setSidebarSectionExpanded(sectionId, expanded, persist = true) {
  if (!sectionId) return;
  state.sidebarSectionState[sectionId] = !!expanded;
  if (persist) persistSidebarSectionState();
}

function toggleSidebarSection(sectionId) {
  if (!sectionId) return;
  setSidebarSectionExpanded(sectionId, !isSidebarSectionExpanded(sectionId));
}

function areAllSidebarSectionsExpanded() {
  return sidebarSectionIDs().every(sectionId => isSidebarSectionExpanded(sectionId));
}

function setAllSidebarSectionsExpanded(expanded, persist = true) {
  for (const sectionId of sidebarSectionIDs()) {
    setSidebarSectionExpanded(sectionId, expanded, false);
  }
  if (persist) persistSidebarSectionState();
}

function normalizedNavigationFolders() {
  const folders = Array.isArray(state.navigationFolders) ? state.navigationFolders : [];
  const architecture = folders.find(folder => folder?.id === 'architecture') || BUILTIN_NAVIGATION_FOLDERS[0];
  const product = folders.find(folder => folder?.id === 'product') || BUILTIN_NAVIGATION_FOLDERS[1];
  const seenPaths = new Set([architecture.path, product.path]);
  const configured = folders.filter(folder => {
    if (!folder || folder.source !== 'config' || !folder.path || seenPaths.has(folder.path)) return false;
    seenPaths.add(folder.path);
    return true;
  });
  return [architecture, product, ...configured];
}

function navigationFolderGroupID(folder) {
  return `group:folder:${folder.id || folder.path}`;
}

function navigationFolderSectionIDs() {
  return normalizedNavigationFolders()
    .filter(folder => folder.source === 'config')
    .map(folder => navigationFolderGroupID(folder));
}

function sidebarSectionIDs() {
  return Array.from(new Set([
    ...Object.keys(SIDEBAR_SECTION_DEFAULTS),
    ...navigationFolderSectionIDs(),
  ]));
}


/**
 * entityViewTab controls which pane is shown in entity view.
 * Values: 'overview' | 'info' | 'transitions' | 'files' | 'dashboard'
 * Default is 'overview' (set by navigateToEntity).
 */
let entityViewTab = 'overview';

// ============================================================
// Edit mode state variables (T-E27-F07-004)
// ============================================================
/** Whether the content pane is in edit mode. */
let editMode = false;
/** Raw markdown before edit — used by Cancel to restore the previous view. */
let editOriginalContent = '';
/** Relative path from FileResponse — sent to PUT /api/v1/edit/file. */
let editFilePath = '';
/** The pane element that owns the current edit UI. */
let editPaneEl = null;


// ============================================================
// SECTION: UI Feedback Helpers
// ============================================================

/**
 * Displays a dismissible error banner at the top of the content area.
 * Also logs the message to the console for debugging.
 * @param {string} message - Human-readable error description
 */
function showError(message) {
  console.error('[viewer] Error:', message);
  // Remove any existing error banner
  const existing = document.getElementById('error-banner');
  if (existing) existing.remove();

  const banner = document.createElement('div');
  banner.id = 'error-banner';
  banner.className = 'error-banner';
  banner.innerHTML = `
    <span class="error-banner-msg">${escapeHtml(message)}</span>
    <button class="error-banner-dismiss" aria-label="Dismiss">✕</button>
  `;
  banner.querySelector('.error-banner-dismiss').addEventListener('click', () => banner.remove());

  // Insert at the top of #content (before any other children)
  const content = document.getElementById('content');
  content.insertBefore(banner, content.firstChild);
}

/**
 * Shows a loading overlay/spinner in the content area.
 * Clears content and inserts a centered loading indicator.
 */
function showLoading() {
  const content = document.getElementById('content');
  // Remove pick-folder-screen temporarily hidden by CSS; we inject a loader
  let loader = document.getElementById('loading-indicator');
  if (!loader) {
    loader = document.createElement('div');
    loader.id = 'loading-indicator';
    loader.className = 'loading-indicator';
    loader.innerHTML = '<div class="loading-spinner"></div><div class="loading-text">Loading project data…</div>';
    content.appendChild(loader);
  }
  loader.style.display = 'flex';
}

/**
 * Hides the loading overlay previously shown by showLoading().
 */
function hideLoading() {
  const loader = document.getElementById('loading-indicator');
  if (loader) loader.remove();
}

/**
 * Escapes HTML special characters to prevent XSS in dynamic content.

/**
 * Shows a brief toast notification.
 * @param {string} message
 * @param {'info'|'error'} [type='info']
 */
function showToast(message, type) {
  const container = document.getElementById('toast-container');
  if (!container) return;
  const toast = document.createElement('div');
  toast.className = 'toast' + (type === 'error' ? ' toast-error' : '');
  toast.textContent = message;
  container.appendChild(toast);
  setTimeout(() => toast.remove(), 2500);
}

async function openSpecModal(key) {
  const modal = document.getElementById('spec-modal');
  const body  = document.getElementById('spec-modal-body');
  if (!modal || !body) return;
  body.innerHTML = '<div class="content-placeholder">Loading spec…</div>';
  modal.style.display = 'block';
  const resp = await actions.apiGetFile(key);
  if (!resp || !resp.exists) {
    body.innerHTML = '<div class="content-placeholder">No spec file found for this entity.</div>';
    return;
  }
  actions.renderMarkdownFromString(resp.content || '', body);
}

function closeSpecModal() {
  const modal = document.getElementById('spec-modal');
  if (modal) modal.style.display = 'none';
}


const state = {
  appState,
  selectedKey,
  sprintViewTab,
  sprintSelectedKey,
  sprintOverviewData,
  sprintOverviewLoading,
  sprintOverviewLoaded,
  sprintOverviewError,
  sprintPlanData,
  sprintPlanLoading,
  sprintPlanLoaded,
  sprintPlanError,
  sprintReportData,
  sprintReportLoading,
  sprintReportLoaded,
  sprintReportError,
  sprintTreeExpandedScopes,
  sprintPlanFilters,
  sprintPlanSelection,
  cameFromSprint,
  treeData,
  hierarchyData,
  summaryData,
  recentActivity,
  workflowMeta,
  showCompleted,
  showAllFiles,
  projectName,
  expandedEpics,
  expandedFeatures,
  sidebarSectionState,
  navigationFolders,
  vocabulary,
  activeTagFilter,
  entityViewTab,
  editMode,
  editOriginalContent,
  editFilePath,
  editPaneEl,
  notesCache: new Map(),
  relatedDocsCache: new Map(),
  folderFilesCache: new Map(),
};

// Late-bound cross-layer callbacks populated once by app.js to keep imports acyclic.
const actions = {};

export { BUILTIN_NAVIGATION_FOLDERS, SIDEBAR_SECTION_DEFAULTS, SIDEBAR_SECTION_STORAGE_KEY, SIDEBAR_WIDTH_DEFAULT, SIDEBAR_WIDTH_MAX, SIDEBAR_WIDTH_MIN, SIDEBAR_WIDTH_STORAGE_KEY, actions, areAllSidebarSectionsExpanded, closeSpecModal, hideLoading, isSidebarSectionExpanded, loadSidebarSectionState, navigationFolderGroupID, navigationFolderSectionIDs, normalizedNavigationFolders, openSpecModal, persistSidebarSectionState, setAllSidebarSectionsExpanded, setSidebarSectionExpanded, showError, showLoading, showToast, sidebarSectionIDs, state, toggleSidebarSection };
