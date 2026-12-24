'use strict';
import { actions, showToast, state } from './state.js';
import { apiGetFile } from './api-core.js';
import { isValidSprintViewTab, loadProjectData, updateHeaderModeButtons } from './loader.js';
import { renderMarkdownFromString } from './markdown-mermaid.js';
import { cancelEdit } from './markdown-edit.js';
import { findEntityByKey } from './entity-properties.js';
import { navigateToEntity } from './dashboard-core.js';
import { renderDashboard } from './dashboard-charts.js';
import { renderSprintItemRow } from './sprint-plan-report.js';
import { renderSprintMode, renderSprintModePanels } from './sprint-mode.js';
import { renderEntityView } from './entity-view.js';
import { parentDir, renderDocView, renderFolderFilesPane, renderPickFolder } from './doc-folder-views.js';
import { initSidebarResizer, scrollSidebarToKey } from './sidebar-nodes.js';
import { renderSidebar } from './sidebar.js';

// ============================================================
// SECTION: State Machine — render() Dispatcher
// ============================================================

/**
 * Main render dispatcher. Reads appState and calls the
 * appropriate render function. Also updates body class
 * for CSS-driven show/hide of header/sidebar.
 */
function render() {
  const body = document.body;
  // Remove all state classes
  body.className = body.className.replace(/\bstate-\S+/g, '').trim();
  // Add current state class
  body.classList.add('state-' + state.appState);
  updateHeaderModeButtons();

  switch (state.appState) {
    case 'pick_folder':
      renderPickFolder();
      break;
    case 'dashboard':
      renderSidebar();
      renderDashboard();
      break;
    case 'sprint':
      renderSidebar();
      renderSprintMode();
      break;
    case 'entity_view':
      renderSidebar();
      renderEntityView();
      break;
    case 'doc_view':
      renderSidebar();
      renderDocView();
      break;
    default:
      renderPickFolder();
  }
}

/**
 * Saves the current navigation state to browser history so the back button works.
 * Call after every intentional navigation (entity select, doc open, dashboard).
 * Encodes entity key and tab into the URL as query params so bookmarks and
 * page refreshes restore the correct view (T-E27-F09-012).
 */
function pushNavState() {
  const navState = { appState: state.appState, selectedKey: state.selectedKey, entityViewTab: state.entityViewTab, sprintViewTab: state.sprintViewTab, sprintSelectedKey: state.sprintSelectedKey, cameFromSprint: state.cameFromSprint };
  const url = new URL(window.location.href);
  if (state.appState === 'entity_view' && state.selectedKey) {
    url.searchParams.set('entity', state.selectedKey);
    url.searchParams.set('tab', state.entityViewTab || 'overview');
  } else {
    url.searchParams.delete('entity');
    url.searchParams.delete('tab');
  }
  history.pushState(navState, '', url);
}

/**
 * Updates the current history entry in-place (no new back-button entry).
 * Use for tab switches within an entity view — the URL stays bookmarkable
 * but the back button is not polluted with per-tab clicks.
 */
function replaceNavState() {
  const navState = { appState: state.appState, selectedKey: state.selectedKey, entityViewTab: state.entityViewTab, sprintViewTab: state.sprintViewTab, sprintSelectedKey: state.sprintSelectedKey, cameFromSprint: state.cameFromSprint };
  const url = new URL(window.location.href);
  if (state.appState === 'entity_view' && state.selectedKey) {
    url.searchParams.set('entity', state.selectedKey);
    url.searchParams.set('tab', state.entityViewTab || 'overview');
  } else {
    url.searchParams.delete('entity');
    url.searchParams.delete('tab');
  }
  history.replaceState(navState, '', url);
}

/**
 * Restores app state from a history entry (called on popstate).
 */
function restoreNavState(navState) {
  if (!navState) return;
  state.appState      = navState.appState      || 'dashboard';
  state.selectedKey   = navState.selectedKey   || null;
  state.entityViewTab = navState.entityViewTab || 'overview';
  state.sprintViewTab = isValidSprintViewTab(navState.sprintViewTab) ? navState.sprintViewTab : 'overview';
  state.sprintSelectedKey = navState.sprintSelectedKey || null;
  state.cameFromSprint = !!navState.cameFromSprint;
  render();
}

function switchTopLevelMode(mode, options) {
  const opts = options || {};
  if (mode === 'sprint') {
    state.sprintViewTab = isValidSprintViewTab(state.sprintViewTab) ? state.sprintViewTab : 'overview';
    state.appState = 'sprint';
    state.cameFromSprint = false;
    if (!opts.keepSelection) {
      state.selectedKey = state.sprintSelectedKey || null;
    }
    if (opts.pushState === false) {
      replaceNavState();
    } else {
      pushNavState();
    }
    render();
    return;
  }

  if (mode === 'dashboard') {
    state.appState = 'dashboard';
    state.selectedKey = null;
    state.sprintSelectedKey = state.sprintSelectedKey || null;
    state.cameFromSprint = false;
    if (opts.pushState === false) {
      replaceNavState();
    } else {
      pushNavState();
    }
    render();
    return;
  }
}


// ============================================================
// SECTION: Event Wiring
// ============================================================

function initApp() {
  initSidebarResizer();

  // Auto-load project data immediately — shark web is always pre-connected to
  // a single project, so no folder selection is needed.
  loadProjectData();

  // Pick Folder button (main screen) — triggers full data load
  document.getElementById('pick-folder-btn').addEventListener('click', () => {
    loadProjectData();
  });

  // Browser popstate — restore state when back/forward is pressed
  window.addEventListener('popstate', (e) => {
    restoreNavState(e.state);
  });

  // Header: Dashboard title → return to dashboard
  document.getElementById('header-dashboard-btn').addEventListener('click', () => {
    if (state.appState === 'entity_view' || state.appState === 'doc_view' || state.appState === 'sprint') {
      state.cameFromSprint = false;
      switchTopLevelMode('dashboard', { pushState: false });
    }
  });

  // Header: Sprint mode entry → switch to sprint overview shell
  document.getElementById('header-sprint-btn').addEventListener('click', () => {
    switchTopLevelMode('sprint');
  });

  // Header: Refresh button → reload all cached data
  document.getElementById('header-refresh-btn').addEventListener('click', () => {
    loadProjectData();
  });

  // Header: Pick Folder button → return to pick_folder
  document.getElementById('header-pick-folder-btn').addEventListener('click', () => {
    state.appState = 'pick_folder';
    render();
  });

  // Global copy button delegation — handles .copy-btn elements anywhere in the document
  document.addEventListener('click', (e) => {
    const btn = e.target.closest('.copy-btn');
    if (!btn) return;
    const value = btn.dataset.copyValue || '';
    if (navigator.clipboard) {
      navigator.clipboard.writeText(value)
        .then(() => showToast('Copied!'))
        .catch(() => showToast('Copy failed', 'error'));
    } else {
      showToast('Clipboard unavailable', 'error');
    }
  });

  // Keyboard: Escape → cancel edit first, then close open drawer, then go back in history
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      const { appState, entityViewTab, editMode } = state;
      if (editMode) {
        cancelEdit();
        return;
      }
      if (appState === 'entity_view' && entityViewTab === 'transitions') {
        // Transitions drawer open — close it first
        state.entityViewTab = 'info';
        renderEntityView();
      } else if (appState === 'entity_view' || appState === 'doc_view') {
        history.back();
      }
    }
  });

  // Keyboard: Enter / Space → activate any [data-navigate-key][role="button"] element.
  // Added once globally for breadcrumb segments, child-table KEY cells, and any other
  // keyboard-focusable navigation targets. REQ-NF-002, AC-NF-002.1, E27-F09-005.
  document.addEventListener('keydown', e => {
    if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[data-navigate-key][role="button"]')) {
      e.preventDefault();
      const k = e.target.getAttribute('data-navigate-key');
      if (k) navigateToEntity(k);
    }
  });
}

Object.assign(actions, {
  apiGetFile,
  findEntityByKey,
  navigateToEntity,
  parentDir,
  pushNavState,
  render,
  renderEntityView,
  renderFolderFilesPane,
  renderMarkdownFromString,
  renderSidebar,
  renderSprintItemRow,
  renderSprintMode,
  renderSprintModePanels,
  replaceNavState,
  scrollSidebarToKey,
  switchTopLevelMode,
});

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initApp);
} else {
  initApp();
}

export { initApp, pushNavState, render, replaceNavState, restoreNavState, switchTopLevelMode };
