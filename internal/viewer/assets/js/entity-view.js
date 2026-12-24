'use strict';
import { TAB_DISPLAY_NAMES, escapeHtml, formatDateTime, formatDuration, getContrastColor, getStatusColor } from './utils.js';
import { actions, state } from './state.js';
import { apiGetFile, apiGetHistory } from './api-core.js';
import { renderTagChipsHtml } from './loader.js';
import { renderMarkdownFromString } from './markdown-mermaid.js';
import { cancelEdit, enterEditMode } from './markdown-edit.js';
import { findEntityByKey, renderPropertiesPanel } from './entity-properties.js';
import { renderMutationControls } from './entity-mutation-forms.js';
import { wireMutationControls } from './entity-mutation-actions.js';
import { renderOverviewPane } from './overview-pane.js';
import { navigateToEntity } from './dashboard-core.js';
import { renderEpicDashboardPane } from './dashboard-charts.js';

// ============================================================
// === ENTITY VIEW ===
// ============================================================

/**
 * Renders the breadcrumb navigation bar for an entity.
 * Builds the parent chain from hierarchyData without a network call.
 * Returns an HTML string to insert between the entity title and the properties panel.
 * REQ-F-003, AC-003.1–AC-003.4, E27-F09-005.
 * Appends the active tab name as the final plain-text segment (T-E27-F09-012).
 * @param {Object} entity - entity object with type, key, and parent fields
 * @returns {string} HTML string for the breadcrumb
 */
function renderBreadcrumb(entity) {
  if (!entity) return '';
  const chain = []; // [{key}]
  switch (entity.type) {
    case 'task': {
      // entity.parent = feature key (set by findEntityByKey)
      // Derive epic key by looking up the parent feature in treeData
      const featureKey = entity.parent;
      let epicKey = null;
      if (featureKey && Array.isArray(state.treeData)) {
        for (const epic of state.treeData) {
          const features = Array.isArray(epic.features) ? epic.features : [];
          if (features.some(f => f.key === featureKey)) { epicKey = epic.key; break; }
        }
      }
      if (epicKey) chain.push({ key: epicKey });
      if (featureKey) chain.push({ key: featureKey });
      chain.push({ key: entity.key });
      break;
    }
    case 'feature': {
      // entity.parent = epic key (set by findEntityByKey)
      if (entity.parent) chain.push({ key: entity.parent });
      chain.push({ key: entity.key });
      break;
    }
    case 'epic':
      chain.push({ key: entity.key });
      break;
    default:
      return ''; // bug / change-card / tech-debt / idea — no breadcrumb
  }
  // Filter out segments with undefined/empty keys (guard for missing parent data)
  const validChain = chain.filter(seg => seg.key);
  if (validChain.length === 0) return '';

  // Mark the last entity segment as current — but only if no tab segment follows.
  // We always append a tab segment when an entity is selected.
  const tabName = TAB_DISPLAY_NAMES[state.entityViewTab] || state.entityViewTab;
  // All entity segments are navigable (not current) because the tab segment is the real current.
  const segHtml = validChain.map(seg =>
    `<span class="breadcrumb-seg" role="button" tabindex="0" data-navigate-key="${escapeHtml(seg.key)}">${escapeHtml(seg.key)}</span>`
  ).join('<span class="breadcrumb-sep">›</span>');

  // Tab segment: plain text, not a link (isCurrent: true styling)
  const tabSegHtml = `<span class="breadcrumb-sep">›</span><span class="breadcrumb-seg current">${escapeHtml(tabName)}</span>`;

  return `<div class="breadcrumb">${segHtml}${tabSegHtml}</div>`;
}


/**
 * Renders the markdown content pane for an entity.
 * Calls apiGetFile(key), renders with Marked.js (or fallback <pre>).
 * Sets innerHTML of paneEl when done.
 * Also stores raw content and file path for the Edit flow.
 * @param {string} key - entity key
 * @param {HTMLElement} paneEl - container element to update
 */
async function renderMarkdownPane(key, paneEl) {
  if (!paneEl) return;

  // Reset edit mode state whenever we load a new pane.
  state.editMode = false;

  // Render spec-pane-header with inline Edit toggle (AC-002.2, AC-T4).
  // The entity is resolved from the current selectedKey; canEdit depends on file_path.
  const specEntity = findEntityByKey(key || state.selectedKey);
  const canEdit = !!(specEntity && (specEntity.file_path || specEntity.linked_content_path));
  const editToggleHtml = canEdit
    ? `<button class="inline-edit-btn" id="ev-inline-edit">\u270e Edit</button>`
    : '';
  paneEl.innerHTML = `
    <div class="spec-pane-header">${editToggleHtml}</div>
    <div id="spec-body"><div class="loading-indicator" style="padding:40px 0"><div class="loading-spinner"></div><div class="loading-text">Loading content\u2026</div></div></div>
  `;

  // Wire the inline Edit button now that it's in the DOM (AC-002.3)
  const inlineEditBtn = paneEl.querySelector('#ev-inline-edit');
  if (inlineEditBtn) {
    inlineEditBtn.addEventListener('click', () => {
      if (state.editMode) {
        // Toggle back to view mode
        cancelEdit();
      } else {
        enterEditMode(paneEl.querySelector('#spec-body') || paneEl);
      }
    });
  }

  const response = await apiGetFile(key);
  const specBody = paneEl.querySelector('#spec-body') || paneEl;

  if (!response) {
    specBody.innerHTML = `<div class="content-placeholder">Failed to load content for this entity.</div>`;
    return null;
  }

  if (!response.exists) {
    specBody.innerHTML = `<div class="content-placeholder">No content available for this entity.</div>`;
    return response;
  }

  const rawContent = response.content || '';

  // Store edit state for this pane.
  state.editOriginalContent = rawContent;
  state.editFilePath = response.path || '';
  state.editPaneEl = specBody;

  renderMarkdownFromString(rawContent, specBody);
  return response;
}


/**
 * Renders the Entity View (State 3).
 * Shows entity properties panel, Info/Transitions toggle, and content pane.
 */
function renderEntityView() {
  const content = document.getElementById('content');

  const entity = findEntityByKey(state.selectedKey);
  const isEpic = entity?.type === 'epic';
  const isSimpleEntity = entity && (entity.type === 'bug' || entity.type === 'change_card' || entity.type === 'tech_debt' || entity.type === 'idea' || entity.type === 'question');

  // Guard: if history state restored 'dashboard' for a non-epic, coerce to 'overview' (AC-001.5)
  if (state.entityViewTab === 'dashboard' && !isEpic) {
    state.entityViewTab = 'overview';
  }
  // Guard: bug/change-card/tech-debt/idea do not support 'overview' pane — coerce to 'info'
  if (state.entityViewTab === 'overview' && isSimpleEntity) {
    state.entityViewTab = 'info';
  }

  // Build header and toggle bar
  const title = entity ? escapeHtml(entity.title || entity.key || state.selectedKey) : escapeHtml(state.selectedKey || '');
  const keyLabel = escapeHtml(state.selectedKey || '');

  const overviewActive = state.entityViewTab === 'overview'    ? ' active' : '';
  const dashActive     = state.entityViewTab === 'dashboard'   ? ' active' : '';
  const infoActive     = state.entityViewTab === 'info'        ? ' active' : '';
  const transActive    = state.entityViewTab === 'transitions' ? ' active' : '';
  const filesActive    = state.entityViewTab === 'files'       ? ' active' : '';

  // Overview button: shown for epic/feature/task, not for bug/change-card/tech-debt/idea (AC-001.2, AC-001.3)
  const overviewBtnHtml = !isSimpleEntity
    ? `<button class="toggle-btn${overviewActive}" id="ev-tab-overview">Overview</button>`
    : '';

  // Dashboard button is only rendered for epics (AC-001.2, AC-001.3)
  const dashBtnHtml = isEpic
    ? `<button class="toggle-btn${dashActive}" id="ev-tab-dashboard">Dashboard</button>`
    : '';

  const entityDir = entity ? (entity.file_path || entity.linked_content_path || '') : '';
  const filesDirPath = entityDir ? actions.parentDir(entityDir) : '';
  const filesBtnHtml = filesDirPath ? `<button class="toggle-btn${filesActive}" id="ev-tab-files">Files</button>` : '';

  // Tag chips: render only when entity has tags (AC-11, REQ-F-016, AC-T2)
  const tagChipsHtml = entity ? (renderTagChipsHtml(entity) || '') : '';

  // Edit button is now inside the Spec pane (renderMarkdownPane), NOT in the toggle bar (AC-002.1)
  const html = `
    ${entity ? renderBreadcrumb(entity) : ''}
    <div class="entity-view-header">
      <div class="entity-view-title">${title}</div>
      <div class="entity-view-key-row">
        <div class="entity-view-key">${keyLabel}</div>
        ${entity ? `<button class="copy-btn copy-key-btn" data-copy-value="${escapeHtml(entity.key || keyLabel)}" title="Copy key">⎘</button>` : ''}
      </div>
      ${state.cameFromSprint ? `<button class="content-back-link" id="ev-back-to-sprint">Back to Sprint</button>` : ''}
      ${tagChipsHtml}
    </div>
    ${entity ? renderPropertiesPanel(entity) : ''}
    ${entity ? renderMutationControls(entity) : ''}
    <div class="toggle-bar">
      ${overviewBtnHtml}
      <button class="toggle-btn${infoActive}"  id="ev-tab-info">Spec</button>
      <button class="toggle-btn${transActive}" id="ev-tab-transitions">History</button>
      ${dashBtnHtml}
      ${filesBtnHtml}
    </div>
    <div id="ev-content-pane"></div>
  `;

  content.innerHTML = html;

  wireMutationControls(entity);

  // Wire breadcrumb segment clicks → navigateToEntity
  content.querySelectorAll('.breadcrumb-seg[data-navigate-key]').forEach(el => {
    el.addEventListener('click', () => {
      const k = el.getAttribute('data-navigate-key');
      if (k) navigateToEntity(k);
    });
  });

  // Wire Overview tab button (epic/feature/task only)
  const overviewTabBtn = document.getElementById('ev-tab-overview');
  if (overviewTabBtn) {
    overviewTabBtn.addEventListener('click', () => {
      if (state.entityViewTab !== 'overview') { state.entityViewTab = 'overview'; actions.pushNavState(); renderEntityView(); }
    });
  }

  // Wire Dashboard tab button (epics only)
  const dashTabBtn = document.getElementById('ev-tab-dashboard');
  if (dashTabBtn) {
    dashTabBtn.addEventListener('click', () => {
      if (state.entityViewTab !== 'dashboard') { state.entityViewTab = 'dashboard'; actions.pushNavState(); renderEntityView(); }
    });
  }

  // Wire toggle buttons
  document.getElementById('ev-tab-info').addEventListener('click', () => {
    if (state.entityViewTab !== 'info') { state.entityViewTab = 'info'; actions.pushNavState(); renderEntityView(); }
  });
  document.getElementById('ev-tab-transitions').addEventListener('click', () => {
    if (state.entityViewTab !== 'transitions') { state.entityViewTab = 'transitions'; actions.pushNavState(); renderEntityView(); }
  });
  const filesTabBtn = document.getElementById('ev-tab-files');
  if (filesTabBtn) {
    filesTabBtn.addEventListener('click', () => {
      if (state.entityViewTab !== 'files') { state.entityViewTab = 'files'; actions.pushNavState(); renderEntityView(); }
    });
  }
  const backToSprintBtn = document.getElementById('ev-back-to-sprint');
  if (backToSprintBtn) {
    backToSprintBtn.addEventListener('click', () => {
      state.cameFromSprint = false;
      actions.switchTopLevelMode('sprint', { pushState: false });
    });
  }

  const paneEl = document.getElementById('ev-content-pane');

  if (state.entityViewTab === 'overview') {
    // Overview pane — dispatcher for epic/feature/task (AC-T3)
    renderOverviewPane(entity, paneEl);
  } else if (state.entityViewTab === 'dashboard' && isEpic) {
    renderEpicDashboardPane(entity.key, paneEl);
  } else if (state.entityViewTab === 'info') {
    // Async: fetch and render markdown content (Edit toggle now rendered inside pane — AC-002.2)
    renderMarkdownPane(state.selectedKey, paneEl);
  } else if (state.entityViewTab === 'files') {
    actions.renderFolderFilesPane(filesDirPath, paneEl);
  } else {
    // Transitions view
    paneEl.innerHTML = `<div class="history-drawer"><div class="content-placeholder">Loading transition history\u2026</div></div>`;
    apiGetHistory(state.selectedKey).then(historyResp => {
      // API returns {entity_type, entity_key, records: [...]}
      const history = historyResp?.records;
      if (!Array.isArray(history) || history.length === 0) {
        paneEl.innerHTML = `<div class="history-drawer"><div class="content-placeholder">No transition history found.</div></div>`;
        return;
      }
      // Sort reverse-chronological (most recent first)
      // History records use 'changed_at' (EntityHistory model field)
      const sorted = [...history].sort((a, b) => {
        const ta = a.changed_at || a.created_at || a.timestamp || '';
        const tb = b.changed_at || b.created_at || b.timestamp || '';
        return tb.localeCompare(ta);
      });
      let rows = '';
      for (let i = 0; i < sorted.length; i++) {
        const entry = sorted[i];
        const date     = escapeHtml(formatDateTime(entry.changed_at || entry.created_at || entry.timestamp || ''));
        const from     = entry.from_status || entry.from || '';
        const to       = entry.to_status   || entry.to   || '';
        const note     = escapeHtml(entry.note || entry.reason || '');
        const fromC = getStatusColor(from);
        const fromBadge = `<span class="status-badge status-badge-sm" style="background:${escapeHtml(fromC)};color:${getContrastColor(fromC)}">${escapeHtml(from.replace(/_/g,' '))}</span>`;
        const toC   = getStatusColor(to);
        const toBadge   = `<span class="status-badge status-badge-sm" style="background:${escapeHtml(toC)};color:${getContrastColor(toC)}">${escapeHtml(to.replace(/_/g,' '))}</span>`;
        // Duration: time the entity spent in from_status before this transition.
        // sorted is newest-first, so sorted[i+1] is the prior transition.
        // For the oldest entry, fall back to entity.created_at.
        let duration = '—';
        const tThis = new Date(entry.changed_at || entry.created_at || entry.timestamp || '');
        const prevTs = i + 1 < sorted.length
          ? (sorted[i + 1].changed_at || sorted[i + 1].created_at || sorted[i + 1].timestamp || '')
          : (entity?.created_at || '');
        if (prevTs) {
          const tPrev = new Date(prevTs);
          if (!isNaN(tThis) && !isNaN(tPrev) && tThis >= tPrev) {
            duration = formatDuration(tThis - tPrev);
          }
        }
        const durationCell = duration === '—' ? '—' : `for ${duration}`;
        rows += `<tr>
          <td class="history-date">${date}</td>
          <td class="history-badge-cell">${fromBadge}</td>
          <td class="history-duration">${durationCell}</td>
          <td class="history-arrow-cell">\u2192</td>
          <td class="history-badge-cell">${toBadge}</td>
          <td class="activity-note">${note}</td>
        </tr>`;
      }
      paneEl.innerHTML = `
        <div class="history-drawer">
          <table class="history-table">
            <tbody>${rows}</tbody>
          </table>
        </div>`;
    });
  }
}

export { renderBreadcrumb, renderEntityView, renderMarkdownPane };
