'use strict';
import { FOLDER_KEY_PREFIX, escapeHtml } from './utils.js';
import { actions, state } from './state.js';
import { apiGetFolderFiles } from './api-mutations.js';
import { enterEditMode } from './markdown-edit.js';
import { renderMarkdownPane } from './entity-view.js';

// ============================================================
// SECTION: Pick Folder Screen
// ============================================================

/**
 * Renders the Pick Folder screen (State 1).
 * Centered layout: SVG folder icon, heading, instruction,
 * button, read-only note. Header and sidebar are hidden
 * via CSS (.state-pick-folder rules).
 *
 * The "Pick Folder" button will be wired to API load
 * logic in Task 2. For now it is a stub.
 */
function renderPickFolder() {
  // The pick-folder-screen div is shown/hidden via CSS class.
  // Content area cleared for other views; for pick_folder the
  // #pick-folder-screen inside #content is shown by CSS.
  const content = document.getElementById('content');
  // Remove any non-pick-folder children injected by other render fns
  Array.from(content.children).forEach(child => {
    if (child.id !== 'pick-folder-screen') {
      child.remove();
    }
  });
  // Pick Folder screen is already in the HTML; nothing else to inject.
}


// ============================================================
// === DOC VIEW ===
// ============================================================

/**
 * Renders the Doc View (State 4).
 * Plain markdown rendering — no properties panel, no Info/Transitions toggle.
 * Reuses renderMarkdownPane() for content rendering.
 */
function renderDocView() {
  const content = document.getElementById('content');

  const docKey = state.selectedKey || '';

  if (docKey.startsWith(FOLDER_KEY_PREFIX)) {
    const dirPath = docKey.slice(FOLDER_KEY_PREFIX.length);
    content.innerHTML = `
      <button class="content-back-link" id="doc-back-btn">← Back</button>
      <div class="entity-view-header">
        <div class="entity-view-title ev-title">${escapeHtml(dirPath || 'Folder')}</div>
      </div>
      <div id="doc-content-pane" class="ev-content-pane" style="margin-top:8px"></div>`;
    document.getElementById('doc-back-btn').addEventListener('click', () => history.back());
    renderFolderFilesPane(dirPath, document.getElementById('doc-content-pane'));
    return;
  }

  // Find doc metadata from treeData (docs are nested under epics/features)
  let docMeta = null;
  let parentKey = '';
  if (Array.isArray(state.treeData)) {
    outer:
    for (const epic of state.treeData) {
      const epicDocs = Array.isArray(epic.docs) ? epic.docs : [];
      for (const doc of epicDocs) {
        const k = doc.key || doc.path || doc.title || '';
        if (k === docKey) { docMeta = doc; parentKey = epic.key || ''; break outer; }
      }
      const features = Array.isArray(epic.features) ? epic.features : [];
      for (const feature of features) {
        const fDocs = Array.isArray(feature.docs) ? feature.docs : [];
        for (const doc of fDocs) {
          const k = doc.key || doc.path || doc.title || '';
          if (k === docKey) { docMeta = doc; parentKey = feature.key || epic.key || ''; break outer; }
        }
      }
    }
  }

  // Title: use docMeta title if available; otherwise just the filename (basename of path)
  const rawPath = docMeta ? (docMeta.path || docKey) : docKey;
  const baseName = rawPath.split('/').pop() || rawPath;
  const docTitle = docMeta ? escapeHtml(docMeta.title || baseName) : escapeHtml(baseName);

  // Path subtitle — always the full relative path with a copy button
  const pathCopyBtn = `<button class="copy-btn" data-copy-value="${escapeHtml(rawPath)}" title="Copy path">⎘</button>`;
  const pathSubtitle = `<span style="word-break:break-all;color:var(--fg-dim);font-size:12px;font-family:'SF Mono',monospace">${escapeHtml(rawPath)}</span>${pathCopyBtn}`;

  // Parent row — only shown when there's a real parent key
  const parentRowHtml = parentKey
    ? `<div class="props-grid" style="margin-bottom:0"><span class="props-label">Parent</span><span class="props-value"><span class="mono">${escapeHtml(parentKey)}</span></span></div>`
    : '';

  content.innerHTML = `
    <button class="content-back-link" id="doc-back-btn">← Back</button>
    <div class="entity-view-header" style="display:flex;align-items:flex-start;justify-content:space-between">
      <div>
        <div class="entity-view-title ev-title">${docTitle}</div>
        <div style="display:flex;align-items:center;gap:6px;margin-top:2px">${pathSubtitle}</div>
      </div>
      <button class="toggle-btn ev-edit-btn" id="ev-edit-btn" disabled title="Edit file" style="margin-left:12px;flex-shrink:0;align-self:center">✎ Edit</button>
    </div>
    ${parentRowHtml}
    <div id="doc-content-pane" class="ev-content-pane" style="margin-top:${parentKey ? '16px' : '8px'}"></div>`;
  document.getElementById('doc-back-btn').addEventListener('click', () => history.back());

  // Async render markdown content
  const pane = document.getElementById('doc-content-pane');

  // Wire edit button after DOM is ready
  const docEditBtn = document.getElementById('ev-edit-btn');
  if (docEditBtn) {
    docEditBtn.addEventListener('click', () => {
      enterEditMode(pane.querySelector('#spec-body') || pane);
    });
  }

  renderMarkdownPane(docKey, pane).then((response) => {
    if (!docEditBtn) return;
    const canEditDocFile = !!(response && response.exists && response.path);
    docEditBtn.disabled = !canEditDocFile;
    docEditBtn.title = canEditDocFile ? 'Edit file' : 'This file cannot be edited';
  });
}



/**
 * Fetches and renders the folder files listing in the given pane element.
 * Uses an in-memory cache keyed by dirPath to avoid re-fetching on every tab switch.
 */
async function renderFolderFilesPane(dirPath, paneEl) {
  if (!dirPath) {
    paneEl.innerHTML = `<div class="content-placeholder">No folder path available.</div>`;
    return;
  }

  let result = state.folderFilesCache.get(dirPath);
  if (!result) {
    paneEl.innerHTML = `<div class="content-placeholder">Loading folder files\u2026</div>`;
    try {
      result = await apiGetFolderFiles(dirPath);
      if (result) state.folderFilesCache.set(dirPath, result);
    } catch (err) {
      paneEl.innerHTML = `<div class="content-placeholder">Failed to load folder files.</div>`;
      return;
    }
  }

  if (!result || !result.entries || result.entries.length === 0) {
    paneEl.innerHTML = `<div class="content-placeholder">No files found in <code>${escapeHtml(dirPath)}</code>.</div>`;
    return;
  }

  let html = `<div class="folder-files-pane"><div class="folder-files-header">${escapeHtml(result.dir_path || dirPath)}</div><div class="folder-files-list">`;
  // Add ../ entry when not at the project root
  if (dirPath !== '.' && dirPath !== '') {
    html += `<div class="folder-file-item folder-file-dir" data-folder-path="${escapeHtml(parentDir(dirPath))}">📁 <span class="folder-file-name">../</span></div>`;
  }
  for (const entry of result.entries) {
    const icon = entry.is_dir ? '📁' : fileIcon(entry.name);
    const sizeStr = (!entry.is_dir && entry.size > 0) ? formatFileSize(entry.size) : '';
    const sizeHtml = sizeStr ? `<span class="folder-file-size">${escapeHtml(sizeStr)}</span>` : '';
    if (entry.is_dir) {
      html += `<div class="folder-file-item folder-file-dir" data-folder-path="${escapeHtml(entry.path)}">${icon} <span class="folder-file-name">${escapeHtml(entry.name)}</span>${sizeHtml}</div>`;
    } else {
      html += `<div class="folder-file-item" data-file-path="${escapeHtml(entry.path)}">${icon} <span class="folder-file-name">${escapeHtml(entry.name)}</span>${sizeHtml}</div>`;
    }
  }
  html += `</div></div>`;
  paneEl.innerHTML = html;

  // Single delegated click handler for the whole list
  paneEl.querySelector('.folder-files-list').addEventListener('click', (e) => {
    const item = e.target.closest('.folder-file-item');
    if (!item) return;
    const filePath = item.getAttribute('data-file-path');
    if (filePath) {
      state.selectedKey = filePath;
      state.appState = 'doc_view';
      actions.pushNavState();
      actions.render();
      return;
    }
    const folderPath = item.getAttribute('data-folder-path');
    if (folderPath) {
      actions.pushNavState();
      renderFolderFilesPane(folderPath, paneEl);
    }
  });
}

/**
 * Opens a folder view for the given dirPath by navigating to the nearest
 * entity and opening the Files tab, or rendering directly if no entity found.
 */
function openFolderView(dirPath) {
  // Try to find an entity whose file_path is in this dir
  for (const epic of state.treeData) {
    const epicDir = epic.file_path ? parentDir(epic.file_path) : '';
    if (epicDir === dirPath) {
      state.selectedKey = epic.key;
      state.entityViewTab = 'files';
      state.appState = 'entity_view';
      actions.pushNavState();
      actions.render();
      return;
    }
    for (const feature of (epic.features || [])) {
      const fDir = feature.file_path ? parentDir(feature.file_path) : '';
      if (fDir === dirPath) {
        state.selectedKey = feature.key;
        state.entityViewTab = 'files';
        state.appState = 'entity_view';
        actions.pushNavState();
        actions.render();
        return;
      }
    }
  }
  // No entity found — open doc view with a synthetic folder key
  state.selectedKey = FOLDER_KEY_PREFIX + dirPath;
  state.appState = 'doc_view';
  actions.pushNavState();
  actions.render();
}

/** Returns the parent directory of a relative file path (strips the last segment). */
function parentDir(filePath) {
  const lastSlash = filePath.lastIndexOf('/');
  return lastSlash === -1 ? '.' : filePath.substring(0, lastSlash);
}

/**
 * Returns a file icon character based on the file extension.
 */
function fileIcon(name) {
  const ext = name.split('.').pop().toLowerCase();
  switch(ext) {
    case 'md': case 'markdown': return '📝';
    case 'go': return '🔵';
    case 'js': case 'ts': return '📜';
    case 'json': return '📋';
    case 'yaml': case 'yml': return '⚙️';
    case 'sh': case 'bash': return '💻';
    case 'png': case 'jpg': case 'gif': case 'svg': return '🖼️';
    case 'pdf': return '📄';
    default: return '📃';
  }
}

/**
 * Formats a file size in bytes as a human-readable string.
 */
function formatFileSize(bytes) {
  if (bytes < 1024) return bytes + ' B';
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
  return (bytes / (1024 * 1024)).toFixed(1) + ' MB';
}

export { fileIcon, formatFileSize, openFolderView, parentDir, renderDocView, renderFolderFilesPane, renderPickFolder };
