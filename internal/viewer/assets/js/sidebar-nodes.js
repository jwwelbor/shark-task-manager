'use strict';
import { FOLDER_KEY_PREFIX, escapeHtml, getStatusColor, isCancelledStatus, isHiddenTerminalStatus } from './utils.js';
import { SIDEBAR_WIDTH_DEFAULT, SIDEBAR_WIDTH_MAX, SIDEBAR_WIDTH_MIN, SIDEBAR_WIDTH_STORAGE_KEY, state } from './state.js';
import { buildSizeBadgeHtml } from './entity-properties.js';
import { parentDir } from './doc-folder-views.js';

// ============================================================
// === SIDEBAR ===
// ============================================================

/**
 * Scrolls the sidebar to make the node with the given key visible.
 * Called programmatically when selectedKey is set externally.
 * @param {string} key - entity key matching a data-key attribute in the sidebar
 */
function scrollSidebarToKey(key) {
  if (!key) return;
  const node = document.querySelector(`#sidebar-content [data-key="${CSS.escape(key)}"]`);
  if (node) {
    node.scrollIntoView({ block: 'nearest' });
  }
}

/**
 * Builds an HTML string for a status dot circle.
 * @param {string} status
 * @returns {string} HTML string
 */
function buildStatusDotHtml(status) {
  const color = getStatusColor(status || 'todo');
  return `<span class="status-dot" style="background:${escapeHtml(color)}" title="${escapeHtml(status || '')}"></span>`;
}

/**
 * Builds an HTML string for an arrow button (expandable) or a spacer (non-expandable).
 * @param {boolean} expandable
 * @param {boolean} expanded
 * @param {string} key - used as data attribute for event delegation
 * @returns {string} HTML string
 */
function buildArrowHtml(expandable, expanded, key) {
  if (!expandable) {
    return `<span class="tree-arrow-spacer"></span>`;
  }
  const symbol = expanded ? '▼' : '▶';
  return `<span class="tree-arrow" data-arrow-key="${escapeHtml(key)}">${symbol}</span>`;
}

function clampSidebarWidth(width) {
  const numeric = parseInt(width, 10);
  if (!Number.isFinite(numeric)) return SIDEBAR_WIDTH_DEFAULT;
  return Math.min(SIDEBAR_WIDTH_MAX, Math.max(SIDEBAR_WIDTH_MIN, Math.round(numeric)));
}

function getStoredSidebarWidth() {
  try {
    const raw = localStorage.getItem(SIDEBAR_WIDTH_STORAGE_KEY);
    if (!raw) return SIDEBAR_WIDTH_DEFAULT;
    return clampSidebarWidth(raw);
  } catch (e) {
    return SIDEBAR_WIDTH_DEFAULT;
  }
}

function applySidebarWidth(width, persist) {
  const nextWidth = clampSidebarWidth(width);
  document.documentElement.style.setProperty('--sidebar-width', `${nextWidth}px`);
  const resizer = document.getElementById('sidebar-resizer');
  if (resizer) {
    resizer.setAttribute('aria-valuemin', String(SIDEBAR_WIDTH_MIN));
    resizer.setAttribute('aria-valuemax', String(SIDEBAR_WIDTH_MAX));
    resizer.setAttribute('aria-valuenow', String(nextWidth));
  }
  if (persist) {
    try {
      localStorage.setItem(SIDEBAR_WIDTH_STORAGE_KEY, String(nextWidth));
    } catch (e) {}
  }
  return nextWidth;
}

function toggleTreeNodeExpansion(nodeEl, key) {
  if (!nodeEl || !key) return false;
  if (nodeEl.classList.contains('tree-node-epic')) {
    if (state.expandedEpics.has(key)) {
      state.expandedEpics.delete(key);
    } else {
      state.expandedEpics.add(key);
    }
    return true;
  }
  if (nodeEl.classList.contains('tree-node-feature')) {
    if (state.expandedFeatures.has(key)) {
      state.expandedFeatures.delete(key);
    } else {
      state.expandedFeatures.add(key);
    }
    return true;
  }
  return false;
}

function initSidebarResizer() {
  const resizer = document.getElementById('sidebar-resizer');
  if (!resizer) return;

  applySidebarWidth(getStoredSidebarWidth(), false);

  resizer.addEventListener('pointerdown', e => {
    if (e.button !== 0) return;
    e.preventDefault();
    const startX = e.clientX;
    const startWidth = clampSidebarWidth(getComputedStyle(document.documentElement).getPropertyValue('--sidebar-width'));
    document.body.classList.add('is-resizing-sidebar');

    if (typeof resizer.setPointerCapture === 'function') {
      try { resizer.setPointerCapture(e.pointerId); } catch (err) {}
    }

    const handlePointerMove = moveEvent => {
      const delta = moveEvent.clientX - startX;
      applySidebarWidth(startWidth + delta, false);
    };

    const finishResize = finishEvent => {
      document.body.classList.remove('is-resizing-sidebar');
      applySidebarWidth(parseInt(getComputedStyle(document.documentElement).getPropertyValue('--sidebar-width'), 10), true);
      if (typeof resizer.releasePointerCapture === 'function') {
        try { resizer.releasePointerCapture(finishEvent.pointerId); } catch (err) {}
      }
      resizer.removeEventListener('pointermove', handlePointerMove);
      resizer.removeEventListener('pointerup', finishResize);
      resizer.removeEventListener('pointercancel', finishResize);
    };

    resizer.addEventListener('pointermove', handlePointerMove);
    resizer.addEventListener('pointerup', finishResize);
    resizer.addEventListener('pointercancel', finishResize);
  });
}

/**
 * Builds an HTML string for a single tree node row.
 * @param {Object} opts
 * @param {string} opts.key
 * @param {string} opts.title
 * @param {string} opts.status
 * @param {string} opts.nodeClass - CSS class for indentation level (e.g. 'tree-node-epic')
 * @param {boolean} opts.expandable
 * @param {boolean} opts.expanded
 * @param {boolean} opts.bold - if true wraps key in <strong>
 * @returns {string} HTML string
 */
function buildNodeHtml({ key, title, status, nodeClass, expandable, expanded, bold, size }) {
  const isSelected = key === state.selectedKey;
  const selectedClass = isSelected ? ' selected' : '';
  // Cancelled takes priority over completed (AC-001.4): check isCancelledStatus first.
  const statusClass = isCancelledStatus(status) ? ' entity-cancelled'
    : (status || '') === 'completed' ? ' entity-completed'
    : '';
  const arrowHtml = buildArrowHtml(expandable, expanded, key);
  const dotHtml = buildStatusDotHtml(status);
  const keyLabel = bold
    ? `<strong class="tree-node-key">${escapeHtml(key)}</strong>`
    : `<span class="tree-node-key">${escapeHtml(key)}</span>`;
  const titleHtml = `<span class="tree-node-title">${escapeHtml(title || '')}</span>`;
  const sizeHtml = buildSizeBadgeHtml(size); // E27-F11: size badge (empty string when absent)
  return `<div class="tree-node ${escapeHtml(nodeClass)}${selectedClass}${statusClass}" data-key="${escapeHtml(key)}" data-select-key="${escapeHtml(key)}">${arrowHtml}${dotHtml}<span class="tree-node-label">${keyLabel}${titleHtml}${sizeHtml}</span></div>`;
}

/**
 * Builds an HTML string for a task node.
 * @param {Object} task - task object from hierarchy
 * @returns {string} HTML string
 */
function buildTaskNodeHtml(task) {
  return buildNodeHtml({
    key: task.key || '',
    title: task.title || '',
    status: task.status || 'todo',
    nodeClass: 'tree-node-task',
    expandable: false,
    expanded: false,
    bold: false,
    size: task.size,  // E27-F11: pass size for badge
  });
}

/**
 * Builds an HTML string for a doc node.
 * @param {Object} doc - doc object (has .title and optionally .key or .path)
 * @param {'epic'|'feature'} level
 * @returns {string} HTML string
 */
function buildDocNodeHtml(doc, level) {
  const key = doc.key || doc.path || doc.title || '';
  // Show only the filename portion of path-like keys (e.g. "docs/plan/E27/foo.md" → "foo.md")
  const displayKey = key.includes('/') ? key.split('/').pop() : key;
  const nodeClass = level === 'epic' ? 'tree-node-doc-epic' : 'tree-node-doc-feature';
  return `<div class="tree-node ${nodeClass}" data-key="${escapeHtml(key)}" data-select-key="${escapeHtml(key)}"><span class="tree-arrow-spacer"></span>${buildStatusDotHtml(doc.status || '')}<span class="tree-node-label"><span class="tree-node-key">${escapeHtml(displayKey)}</span><span class="tree-node-title">${escapeHtml(doc.title || '')}</span></span></div>`;
}

/**
 * Builds an HTML string for a feature node and its children (tasks + docs) when expanded.
 * @param {Object} feature - feature object from hierarchy
 * @param {string} epicKey
 * @returns {string} HTML string
 */
function buildFeatureNodeHtml(feature, epicKey) {
  const featureKey = feature.key || '';
  const isExpanded = state.expandedFeatures.has(featureKey);
  let html = buildNodeHtml({
    key: featureKey,
    title: feature.title || '',
    status: feature.status || 'todo',
    nodeClass: 'tree-node-feature',
    expandable: true,
    expanded: isExpanded,
    bold: false,
    size: feature.size,  // E27-F11: pass size for badge
  });

  if (isExpanded) {
    // Render tasks
    const tasks = Array.isArray(feature.tasks) ? feature.tasks : [];
    for (const task of tasks) {
      if (!state.showCompleted && isHiddenTerminalStatus(task.status, 'task')) continue;
      html += buildTaskNodeHtml(task);
    }
    // Render feature-level docs
    const docs = Array.isArray(feature.docs) ? feature.docs : [];
    for (const doc of docs) {
      html += buildDocNodeHtml(doc, 'feature');
    }
    // Render folder files link when showAllFiles is enabled
    if (state.showAllFiles && feature.file_path) {
      const featureDir = parentDir(feature.file_path);
      const folderKey = FOLDER_KEY_PREFIX + featureDir;
      html += `<div class="tree-node tree-node-flat tree-node-folder" data-select-key="${escapeHtml(folderKey)}" data-folder-path="${escapeHtml(featureDir)}"><span class="tree-arrow-spacer"></span><span class="tree-node-folder-icon">📂</span><span class="tree-node-title" style="color:var(--fg-dim);font-style:italic">Folder files</span></div>`;
    }
  }

  return html;
}

/**
 * Builds an HTML string for an epic node and its children (features + docs).
 * Features start collapsed; epics start expanded.
 * @param {Object} epic - epic object from treeData hierarchy
 * @returns {string} HTML string
 */
function buildEpicNodeHtml(epic) {
  const epicKey = epic.key || '';
  const isExpanded = state.expandedEpics.has(epicKey);
  let html = buildNodeHtml({
    key: epicKey,
    title: epic.title || '',
    status: epic.status || 'todo',
    nodeClass: 'tree-node-epic',
    expandable: true,
    expanded: isExpanded,
    bold: true,
    size: epic.size,  // E27-F11: pass size for badge
  });

  if (isExpanded) {
    // Render features
    const features = Array.isArray(epic.features) ? epic.features : [];
    for (const feature of features) {
      if (!state.showCompleted && isHiddenTerminalStatus(feature.status, 'feature')) continue;
      html += buildFeatureNodeHtml(feature, epicKey);
    }
    // Render epic-level docs
    const docs = Array.isArray(epic.docs) ? epic.docs : [];
    for (const doc of docs) {
      html += buildDocNodeHtml(doc, 'epic');
    }
    // Render folder files link when showAllFiles is enabled
    if (state.showAllFiles && epic.file_path) {
      const epicDir = parentDir(epic.file_path);
      const folderKey = FOLDER_KEY_PREFIX + epicDir;
      html += `<div class="tree-node tree-node-flat tree-node-folder" data-select-key="${escapeHtml(folderKey)}" data-folder-path="${escapeHtml(epicDir)}"><span class="tree-arrow-spacer"></span><span class="tree-node-folder-icon">📂</span><span class="tree-node-title" style="color:var(--fg-dim);font-style:italic">Folder files</span></div>`;
    }
  }

  return html;
}

/**
 * Builds the inner HTML for a flat sidebar section.
 * Only called when items is a non-empty array.
 * @param {Array} items - array of items with .key/.title/.status
 * @param {string} entityType
 * @returns {string} HTML string
 */
function buildFlatSectionBodyHtml(items, entityType) {
  if (!Array.isArray(items) || items.length === 0) return '';
  const filtered = state.showCompleted ? items : items.filter(i => !isHiddenTerminalStatus(i.status, entityType));
  if (filtered.length === 0) return '';
  let html = '';
  for (const item of filtered) {
    const key = item.key || String(item.id || '');
    const isSelected = key === state.selectedKey;
    const selectedClass = isSelected ? ' selected' : '';
    // Cancelled takes priority over completed (AC-001.4): check isCancelledStatus first.
    const statusClass = isCancelledStatus(item.status) ? ' entity-cancelled'
      : (item.status || '') === 'completed' ? ' entity-completed'
      : '';
    html += `<div class="tree-node tree-node-flat${selectedClass}${statusClass}" data-key="${escapeHtml(key)}" data-select-key="${escapeHtml(key)}"><span class="tree-arrow-spacer"></span>${buildStatusDotHtml(item.status || '')}<span class="tree-node-label"><span class="tree-node-key">${escapeHtml(key)}</span><span class="tree-node-title">${escapeHtml(item.title || '')}</span>${buildSizeBadgeHtml(item.size)}</span></div>`; // E27-F11: size badge
  }
  return html;
}

function buildFlatSectionHtml(title, items, entityType) {
  return buildFlatSectionBodyHtml(items, entityType);
}

function buildDocsBrowserBodyHtml() {
  const folderKey = FOLDER_KEY_PREFIX + 'docs';
  return `<div class="tree-node tree-node-flat tree-node-folder" data-select-key="${escapeHtml(folderKey)}" data-folder-path="docs"><span class="tree-arrow-spacer"></span><span class="tree-node-folder-icon">📂</span><span class="tree-node-title" style="color:var(--fg-dim);font-style:italic">Browse docs/</span></div>`;
}

function buildNavigationFolderBodyHtml(folder) {
  const folderKey = FOLDER_KEY_PREFIX + folder.path;
  const unavailableClass = folder.exists === false ? ' is-unavailable' : '';
  const unavailableTitle = folder.exists === false ? ' title="Folder was not found"' : '';
  return `<div class="tree-node tree-node-flat tree-node-folder${unavailableClass}" data-select-key="${escapeHtml(folderKey)}" data-folder-path="${escapeHtml(folder.path)}"${unavailableTitle}><span class="tree-arrow-spacer"></span><span class="tree-node-folder-icon">📂</span><span class="tree-node-title" style="color:var(--fg-dim);font-style:italic">${escapeHtml(folder.path)}</span></div>`;
}

export { applySidebarWidth, buildArrowHtml, buildDocNodeHtml, buildDocsBrowserBodyHtml, buildEpicNodeHtml, buildFeatureNodeHtml, buildFlatSectionBodyHtml, buildFlatSectionHtml, buildNavigationFolderBodyHtml, buildNodeHtml, buildStatusDotHtml, buildTaskNodeHtml, clampSidebarWidth, getStoredSidebarWidth, initSidebarResizer, scrollSidebarToKey, toggleTreeNodeExpansion };
