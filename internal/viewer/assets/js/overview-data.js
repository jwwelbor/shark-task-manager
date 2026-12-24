'use strict';
import { escapeHtml, formatDate, getContrastColor, getStatusColor } from './utils.js';
import { actions, state } from './state.js';
import { fetchNotes, fetchRelatedDocs } from './api-mutations.js';

/**
 * Counts items by their .status field. Returns {status: count} map.
 */
function countByStatus(items) {
  const out = {};
  for (const it of items) {
    const s = it.status || 'unknown';
    out[s] = (out[s] || 0) + 1;
  }
  return out;
}

/**
 * Collects all tasks from an epic's feature list.
 * Used for epic-level task rollup (REQ-F-005).
 */
function collectEpicTasks(epic) {
  const tasks = [];
  for (const f of (epic.features || [])) {
    for (const t of (f.tasks || [])) tasks.push(t);
  }
  return tasks;
}

/**
 * Looks up status metadata from the cached workflowMeta.
 * Returns {} if metadata is unavailable (safe degradation).
 */
function statusMeta(status) {
  const levelMeta = (state.workflowMeta && state.workflowMeta.levels && state.workflowMeta.levels.task) || {};
  return (levelMeta.statuses || []).find(s => s.name === status) || {};
}

/**
 * Computes weighted progress percentage from a status→count map.
 * AC-005.3: label = Σ(progress_weight × count) / total_tasks.
 */
function weightedProgress(countsByStatus, total) {
  if (!total) return 0;
  let acc = 0;
  for (const [s, n] of Object.entries(countsByStatus)) {
    const w = statusMeta(s).progress_weight || 0;
    acc += w * n;
  }
  return Math.round((acc / total) * 100);
}

/**
 * Counts tasks by responsibility (agent/human/qa_team) from workflowMeta.
 * AC-006.1 — uses responsibility field, not hardcoded status names.
 */
function workBreakdown(tasks) {
  const buckets = { agent: 0, human: 0, qa_team: 0 };
  for (const t of tasks) {
    const r = statusMeta(t.status).responsibility || 'none';
    if (buckets[r] != null) buckets[r]++;
  }
  return buckets;
}

/**
 * Returns tasks whose status has blocks_feature === true.
 * AC-007.1 — filter uses blocks_feature flag, NOT hardcoded status names.
 */
function actionItems(tasks) {
  return tasks
    .filter(t => statusMeta(t.status).blocks_feature === true)
    .sort((a, b) => {
      const pa = statusMeta(a.status).phase || '';
      const pb = statusMeta(b.status).phase || '';
      if (pa !== pb) return pa.localeCompare(pb);
      const oa = a.execution_order || 0;
      const ob = b.execution_order || 0;
      if (oa !== ob) return oa - ob;
      return (a.key || '').localeCompare(b.key || '');
    });
}

/**
 * Returns a sorted list of statuses ordered by workflow phase then alphabetically.
 * AC-004.5 — uses workflowMeta phase ordering with alphabetical fallback.
 */
function sortedStatuses(statusKeys) {
  const phaseOrder = ['planning', 'development', 'review', 'qa', 'approval', 'done', 'any'];
  return [...statusKeys].sort((a, b) => {
    const pa = statusMeta(a).phase || '';
    const pb = statusMeta(b).phase || '';
    const ia = phaseOrder.indexOf(pa);
    const ib = phaseOrder.indexOf(pb);
    const pia = ia === -1 ? 999 : ia;
    const pib = ib === -1 ? 999 : ib;
    if (pia !== pib) return pia - pib;
    return a.localeCompare(b);
  });
}

/**
 * Wraps content in an .ov-section block with a labelled header.
 * Section header pattern from feature.md.
 */
function sectionShell(label, bodyHtml) {
  return `<div class="ov-section">
    <div class="ov-section-header">${escapeHtml(label)}</div>
    ${bodyHtml}
  </div>`;
}

/**
 * Renders a status badge suitable for overview sections.
 */
function ovStatusBadge(status) {
  const c = getStatusColor(status);
  return `<span class="status-badge status-badge-sm" style="background:${escapeHtml(c)};color:${getContrastColor(c)}">${escapeHtml(status.replace(/_/g,' '))}</span>`;
}

// --- Notes placeholder and async loader (REQ-F-010) ---

/**
 * Returns placeholder HTML for the notes section. loadNotesInto() fills it.
 */
function notesPlaceholder(key) {
  return `<div class="ov-section" data-notes-for="${escapeHtml(key)}">
    <div class="ov-section-header">Notes</div>
    <div class="skeleton" style="height:20px;border-radius:4px;margin:4px 0"></div>
  </div>`;
}

/**
 * Asynchronously fetches notes for key and renders them into el.
 * AC-010.1: caches per session; AC-010.7: skeleton shown until loaded.
 */
async function loadNotesInto(el, key) {
  if (!el) return;
  try {
    const resp = await fetchNotes(key);
    const notes = resp?.notes || [];
    if (notes.length === 0) {
      // AC-010.6: omit section when no notes
      el.style.display = 'none';
      return;
    }
    const maxDefault = 5;
    const renderRows = (list) => list.map(n => {
      const noteTypeColors = {
        decision: '#8e44ad', blocker: '#c0392b', comment: 'var(--fg-dim)',
        solution: '#27ae60', implementation: '#2980b9', question: '#17a2b8',
        rejection: '#e83e8c', reference: 'var(--fg-dim)', future: 'var(--fg-dim)',
        requirement: 'var(--fg-dim)', testing: 'var(--fg-dim)'
      };
      const tc = noteTypeColors[n.note_type] || 'var(--fg-dim)';
      const ts = n.created_at ? formatDate(n.created_at) : '';
      return `<div class="note-row">
        <span class="note-ts">${escapeHtml(ts)}</span>
        <span class="note-type-pill" style="background:${tc};color:#fff">${escapeHtml(n.note_type || '')}</span>
        <span class="note-text" title="${escapeHtml(n.content || '')}">${escapeHtml(n.content || '')}</span>
      </div>`;
    }).join('');

    const shown = notes.slice(0, maxDefault);
    const remaining = notes.slice(maxDefault);
    let bodyHtml = renderRows(shown);
    if (remaining.length > 0) {
      bodyHtml += `<button class="notes-show-more" data-notes-key="${escapeHtml(key)}" data-notes-remaining="${escapeHtml(JSON.stringify(remaining))}">Show ${remaining.length} more</button>`;
    }
    el.innerHTML = `<div class="ov-section-header">Notes</div>${bodyHtml}`;

    // Wire "Show N more" button (AC-010.5)
    const btn = el.querySelector('.notes-show-more');
    if (btn) {
      btn.addEventListener('click', () => {
        const rest = JSON.parse(btn.dataset.notesRemaining || '[]');
        btn.insertAdjacentHTML('beforebegin', renderRows(rest));
        btn.replaceWith((() => { const b = document.createElement('button'); b.className='notes-show-more'; b.textContent='Show less'; b.addEventListener('click',()=>{ loadNotesInto(el, key); }); return b; })());
      });
    }
  } catch (_) {
    // AC-010.6: on error, omit (no broken message for notes)
    el.style.display = 'none';
  }
}

// --- Related docs placeholder and async loader (REQ-F-011) ---

/**
 * Returns placeholder HTML for the related-docs section.
 */
function relatedDocsPlaceholder(key) {
  return `<div class="ov-section" data-docs-for="${escapeHtml(key)}">
    <div class="ov-section-header">Related Docs</div>
    <div class="skeleton" style="height:20px;border-radius:4px;margin:4px 0"></div>
  </div>`;
}

/**
 * Asynchronously fetches related docs for key and renders them into el.
 * AC-011.3: omit section if empty; AC-011.5: show dim error on failure.
 */
async function loadRelatedDocsInto(el, key) {
  if (!el) return;
  try {
    const resp = await fetchRelatedDocs(key);
    const docs = resp?.docs || [];
    if (docs.length === 0) {
      // AC-011.3: omit section when empty
      el.style.display = 'none';
      return;
    }
    const rows = docs.map(d => `<div class="reldoc-row">
      <svg width="12" height="12" viewBox="0 0 12 12" fill="none" style="flex-shrink:0"><rect x="1" y="0.5" width="8" height="11" rx="1" stroke="var(--fg-dim)" stroke-width="1" fill="none"/><line x1="3" y1="3.5" x2="7" y2="3.5" stroke="var(--fg-dim)"/><line x1="3" y1="5.5" x2="7" y2="5.5" stroke="var(--fg-dim)"/><line x1="3" y1="7.5" x2="5" y2="7.5" stroke="var(--fg-dim)"/></svg>
      <span class="reldoc-path" title="${escapeHtml(d.file_path || '')}">${escapeHtml(d.file_path || '')}</span>
      <button class="reldoc-open" data-doc-path="${escapeHtml(d.file_path || '')}">open</button>
    </div>`).join('');
    el.innerHTML = `<div class="ov-section-header">Related Docs</div>${rows}`;

    // Wire open buttons
    el.querySelectorAll('.reldoc-open').forEach(btn => {
      btn.addEventListener('click', () => {
        const p = btn.dataset.docPath;
        if (p && typeof openDocumentByPath === 'function') openDocumentByPath(p);
      });
    });
  } catch (_) {
    // AC-011.5: show dim error message on failure
    el.innerHTML = `<div class="ov-section-header">Related Docs</div><span style="color:var(--fg-dim);font-size:12px">Failed to load docs</span>`;
  }
}

/**
 * Opens a document by its file path in the doc_view, exactly as if the user
 * clicked the doc node in the sidebar tree.
 * @param {string} path - relative file path (e.g. "docs/plan/E07/design.md")
 */
function openDocumentByPath(path) {
  if (!path) return;
  state.selectedKey = path;
  state.appState = 'doc_view';
  actions.pushNavState();
  actions.render();
}

export { actionItems, collectEpicTasks, countByStatus, loadNotesInto, loadRelatedDocsInto, notesPlaceholder, openDocumentByPath, ovStatusBadge, relatedDocsPlaceholder, sectionShell, sortedStatuses, statusMeta, weightedProgress, workBreakdown };
