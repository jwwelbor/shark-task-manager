'use strict';
import { escapeHtml } from './utils.js';
import { state } from './state.js';
import { mutationHeaders } from './api-mutations.js';
import { renderMarkdownFromString } from './markdown-mermaid.js';

// ============================================================
// EDIT MODE (T-E27-F07-004)
// ============================================================

/**
 * Enters edit mode: replaces the rendered markdown in paneEl with a textarea
 * pre-filled with the current raw content and shows Save/Cancel buttons.
 * @param {HTMLElement} paneEl - the pane container to transform
 */
function enterEditMode(paneEl) {
  if (state.editMode) return;  // already editing — don't clobber the textarea
  state.editMode = true;
  state.editPaneEl = paneEl;

  // Update the inline Edit button to show 'View' while in edit mode (AC-002.3).
  // The button is in the spec-pane-header above the spec-body, not in the toggle bar.
  const inlineEditBtn = document.getElementById('ev-inline-edit');
  if (inlineEditBtn) {
    inlineEditBtn.textContent = 'View';
    inlineEditBtn.disabled = false;
  }

  paneEl.innerHTML = `
    <div class="edit-toolbar" id="edit-action-toolbar">
      <button class="open-btn edit-save-btn" id="edit-save-btn">Save</button>
      <button class="open-btn" id="edit-cancel-btn" style="margin-left:6px">Cancel</button>
    </div>
    <div id="edit-error-container"></div>
    <textarea id="edit-textarea"
      style="width:100%;min-height:400px;box-sizing:border-box;background:var(--bg-2);color:var(--fg);border:1px solid var(--border);border-radius:var(--radius);padding:12px;font-family:var(--font-mono,monospace);font-size:13px;resize:vertical;margin-top:8px"
      spellcheck="false">${escapeHtml(state.editOriginalContent)}</textarea>`;

  paneEl.querySelector('#edit-save-btn').addEventListener('click', () => saveEdit());
  paneEl.querySelector('#edit-cancel-btn').addEventListener('click', () => cancelEdit());
}

/**
 * Displays an inline error banner above the textarea during edit mode.
 * @param {string} message - error message to display
 */
function showEditError(message) {
  const container = document.getElementById('edit-error-container');
  if (!container) return;
  container.innerHTML = `
    <div class="error-banner" style="margin-bottom:8px">
      <span class="error-banner-msg">${escapeHtml(message)}</span>
      <button class="error-banner-dismiss" aria-label="Dismiss">&#x2715;</button>
    </div>`;
  container.querySelector('.error-banner-dismiss').addEventListener('click', () => {
    container.innerHTML = '';
  });
}

/**
 * Sends the textarea content to PUT /api/v1/edit/file.
 * On success, exits edit mode and re-renders the updated markdown.
 * On failure, shows an inline error and leaves the textarea open.
 */
async function saveEdit() {
  const textarea = document.getElementById('edit-textarea');
  if (!textarea) return;

  const saveBtn = document.getElementById('edit-save-btn');
  const cancelBtn = document.getElementById('edit-cancel-btn');

  // Disable buttons during in-flight request (AC-T7).
  if (saveBtn) saveBtn.disabled = true;
  if (cancelBtn) cancelBtn.disabled = true;

  const content = textarea.value;

  try {
    const resp = await fetch('/api/v1/edit/file', {
      method: 'PUT',
      headers: mutationHeaders(),
      body: JSON.stringify({ path: state.editFilePath, content: content }),
    });

    if (!resp.ok) {
      const err = await resp.json().catch(() => ({ message: 'Save failed' }));
      showEditError(err.message || 'Save failed');
      if (saveBtn) saveBtn.disabled = false;
      if (cancelBtn) cancelBtn.disabled = false;
      return;
    }

    // Success: update cached raw content and re-render without an extra fetch.
    state.editMode = false;
    state.editOriginalContent = content;
    if (state.editPaneEl) {
      renderMarkdownFromString(content, state.editPaneEl);
    }
  } catch (e) {
    showEditError('Network error: ' + e.message);
    if (saveBtn) saveBtn.disabled = false;
    if (cancelBtn) cancelBtn.disabled = false;
  }
}

/**
 * Cancels edit mode and restores the previously rendered markdown view.
 * No write is issued.
 */
function cancelEdit() {
  state.editMode = false;
  if (state.editPaneEl) {
    renderMarkdownFromString(state.editOriginalContent, state.editPaneEl);
  }
}

export { cancelEdit, enterEditMode, saveEdit, showEditError };
