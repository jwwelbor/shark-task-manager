'use strict';
import { escapeHtml, getStatusColor } from './utils.js';
import { actions, state } from './state.js';
import { findEntityByKey } from './entity-properties.js';

// ============================================================
// === SPRINT MODE ===
// ============================================================

const SPRINT_TAB_DISPLAY_NAMES = {
  overview: 'Overview',
  plan: 'Plan',
  report: 'Report',
};

function sprintBacklogGroups(payload) {
  return Array.isArray(payload?.backlog?.groups) ? payload.backlog.groups : [];
}

function sprintBacklogItems(payload) {
  const items = [];
  for (const group of sprintBacklogGroups(payload)) {
    const statusCategory = group?.status_category || '';
    for (const item of (Array.isArray(group?.items) ? group.items : [])) {
      items.push(Object.assign({ status_category: statusCategory }, item));
    }
  }
  return items;
}

function sprintFindBacklogItem(payload, key) {
  if (!key) return null;
  return sprintBacklogItems(payload).find(item => item.key === key) || null;
}

function sprintItemLabel(item) {
  if (!item) return '';
  return item.title || item.key || '';
}

function sprintItemStatus(item) {
  if (!item) return 'unknown';
  return item.status || item.status_category || 'unknown';
}

function sprintKeyListToEntities(keys) {
  if (!Array.isArray(keys) || keys.length === 0) return [];
  return keys.map(k => findEntityByKey(k) || { key: k, type: 'unknown' });
}

function sprintSummaryCard(label, value, note) {
  return `<div class="sprint-metric-card">
    <div class="sprint-metric-label">${escapeHtml(label)}</div>
    <div class="sprint-metric-value">${value}</div>
    ${note ? `<div class="sprint-metric-note">${note}</div>` : ''}
  </div>`;
}

/**
 * Formats a sprint date range from two ISO date strings (or falsy).
 * Same-year:  "May 8 → May 22"
 * Cross-year: "Dec 30, 2025 → Jan 13, 2026"
 * Missing date renders as "—".
 * @param {string|null|undefined} startISO
 * @param {string|null|undefined} endISO
 * @returns {string}
 */
function sprintFormatRange(startISO, endISO) {
  const startStr = startISO ? String(startISO).split('T')[0] : null;
  const endStr   = endISO   ? String(endISO).split('T')[0]   : null;
  const startYear = startStr ? parseInt(startStr.split('-')[0], 10) : null;
  const endYear   = endStr   ? parseInt(endStr.split('-')[0],   10) : null;
  const crossYear = startYear !== null && endYear !== null && startYear !== endYear;

  const months = ['Jan','Feb','Mar','Apr','May','Jun',
                  'Jul','Aug','Sep','Oct','Nov','Dec'];

  function fmt(dateStr, year) {
    if (!dateStr) return '—';
    const [, monStr, dayStr] = dateStr.split('-');
    const mon = parseInt(monStr, 10) - 1;
    const day = parseInt(dayStr, 10);
    if (isNaN(mon) || isNaN(day)) return '—';
    const monLabel = months[mon];
    return crossYear ? `${monLabel} ${day}, ${year}` : `${monLabel} ${day}`;
  }

  const start = fmt(startStr, startYear);
  const end   = fmt(endStr,   endYear);
  if (start === '—' && end === '—') return 'Date range unavailable';
  return `${escapeHtml(start)} → ${escapeHtml(end)}`;
}

function sprintCapacityStats(rows) {
  const list = Array.isArray(rows) ? rows : [];
  const totals = list.reduce((acc, row) => {
    acc.capacity += Number(row?.capacity_points || 0);
    acc.allocated += Number(row?.allocated_points || 0);
    acc.remaining += Number(row?.remaining || 0);
    acc.unsized += Number(row?.unsized_assigned || 0);
    return acc;
  }, { capacity: 0, allocated: 0, remaining: 0, unsized: 0 });
  const pressure = totals.capacity > 0 ? Math.round((totals.allocated / totals.capacity) * 100) : 0;
  return Object.assign({}, totals, { pressure });
}

function sprintRecentChanges(payload) {
  const itemKeys = new Set(sprintBacklogItems(payload).map(item => item.key));
  return state.recentActivity.filter(entry => {
    const entryKey = entry?.entity_key || entry?.key || '';
    return itemKeys.has(entryKey);
  }).slice(0, 8);
}

// SPRINT_BUCKET_MAP is the single source of truth mapping API status_category
// values to the four display buckets: ready, in_progress, blocked, done.
// AC-005 (spec §1.3): ready_for_development maps to the 'ready' display bucket.
// AC-006: in_development, ready_for_approval, in_progress map to 'in_progress'.
const SPRINT_BUCKET_MAP = {
  todo:                        'ready',
  draft:                       'ready',
  ready_for_development:       'ready',
  in_development:              'in_progress',
  ready_for_approval:          'in_progress',
  in_progress:                 'in_progress',
  in_review:                   'in_progress',
  in_qa:                       'in_progress',
  ready_for_refinement_tech:   'in_progress',
  ready_for_refinement_ba:     'in_progress',
  in_refinement:               'in_progress',
  blocked:                     'blocked',
  completed:                   'done',
  resolved:                    'done',
};

// Returns the sprint display bucket for a status string.
// Reads sprint_bucket directly from the workflowMeta loaded via /api/v1/viewer/workflow-meta.
// Each status in the workflow JSON declares its own sprint_bucket value ("ready",
// "in_progress", "blocked", "done", or absent to hide from the sprint board).
// Falls back to the hardcoded SPRINT_BUCKET_MAP for workflows that predate this field.
function getSprintBucketForStatus(status) {
  if (!status) return undefined;
  if (state.workflowMeta && state.workflowMeta.levels) {
    for (const level of Object.values(state.workflowMeta.levels)) {
      const meta = (level.statuses || []).find(s => s.name === status);
      if (meta) {
        // sprint_bucket present in workflow config — use it directly.
        if (meta.sprint_bucket) return meta.sprint_bucket;
        // sprint_bucket explicitly blank means "hide from sprint board".
        // Only fall through to the legacy map when the field is absent entirely.
        if (Object.prototype.hasOwnProperty.call(meta, 'sprint_bucket')) return undefined;
      }
    }
  }
  return SPRINT_BUCKET_MAP[status];
}

// Returns true if the status counts as "active work" in the sprint.
// Active = maps to 'ready' or 'in_progress' bucket.
function isActiveSprintStatus(status) {
  if (!status) return false;
  const bucket = getSprintBucketForStatus(status);
  if (bucket !== undefined) return bucket === 'ready' || bucket === 'in_progress';
  return ACTIVE_SPRINT_CATEGORIES.has(status);
}

// ACTIVE_SPRINT_CATEGORIES is kept as a fallback for when workflowMeta has not
// yet loaded. The isActiveSprintStatus() function above is the preferred path.
const ACTIVE_SPRINT_CATEGORIES = new Set([
  'ready_for_development',
  'in_development',
  'ready_for_approval',
  'in_progress',
  'in_review',
  'in_qa',
  'ready_for_refinement_tech',
  'ready_for_refinement_ba',
  'in_refinement',
]);

const SPRINT_BUCKET_LABELS = {
  ready:       'Ready',
  in_progress: 'In Progress',
  blocked:     'Blocked',
  done:        'Done',
};

function sprintBucketGroups(payload) {
  // Aggregate items from all status_category groups into the four display buckets.
  const bucketItems = { ready: [], in_progress: [], blocked: [], done: [] };
  for (const group of sprintBacklogGroups(payload)) {
    const category = group?.status_category;
    const bucket = getSprintBucketForStatus(category);
    if (bucket && Array.isArray(group.items)) {
      bucketItems[bucket].push(...group.items);
    }
  }
  return Object.keys(SPRINT_BUCKET_LABELS).map(key => ({
    key,
    label: SPRINT_BUCKET_LABELS[key],
    items: bucketItems[key],
  }));
}

function sprintTreeItemCount(payload) {
  return sprintBacklogItems(payload).length;
}

// renderScopeSnapshot renders the "Assigned Scope Snapshot" one-line bar.
// assignedItems must be an array of sprint backlog items (from sprintBacklogItems).
// Buckets with zero items are omitted from the rendered output (TC-018).
// Returns an HTML string for a section element, or an empty string when
// assignedItems is empty — callers must guard against rendering an empty section.
function renderScopeSnapshot(assignedItems) {
  if (!Array.isArray(assignedItems) || assignedItems.length === 0) {
    return '';
  }
  // Tally items into display buckets using workflow-aware bucket lookup.
  const tally = { ready: 0, in_progress: 0, blocked: 0, done: 0 };
  for (const item of assignedItems) {
    const category = item?.status_category || item?.status || '';
    const bucket = getSprintBucketForStatus(category);
    if (bucket && Object.prototype.hasOwnProperty.call(tally, bucket)) {
      tally[bucket]++;
    }
  }
  // Build pills for non-zero buckets only (TC-018: zero-count pills omitted).
  const bucketOrder = ['ready', 'in_progress', 'blocked', 'done'];
  const pills = bucketOrder
    .filter(key => tally[key] > 0)
    .map(key => `<span class="header-pill">${escapeHtml(SPRINT_BUCKET_LABELS[key])} ${escapeHtml(String(tally[key]))}</span>`)
    .join(' ');
  if (!pills) {
    return '';
  }
  return `<section class="ov-section">
      <div class="ov-section-header">Assigned Scope Snapshot</div>
      <div style="display:flex;gap:6px;flex-wrap:wrap;padding:6px 0;">${pills}</div>
    </section>`;
}

function sprintCatalogRows(rows, currentKey) {
  const list = Array.isArray(rows) ? rows : [];
  return list.map(row => {
    const key = escapeHtml(row?.key || '');
    const name = escapeHtml(row?.name || row?.title || row?.key || 'Unnamed Sprint');
    const status = escapeHtml(String(row?.status || '').replace(/_/g, ' '));
    const selectedClass = row?.key && row.key === currentKey ? ' selected' : '';
    const range = sprintFormatRange(row?.start_date || row?.startDate || row?.start, row?.end_date || row?.endDate || row?.end);
    return `<div class="sprint-item-row${selectedClass}" style="cursor:default">
      <span class="status-badge status-badge-sm">${status || 'sprint'}</span>
      <span class="sprint-item-key">${key}</span>
      <span class="sprint-item-title" title="${name}">${name}</span>
      <span style="margin-left:auto;color:var(--fg-dim);font-size:11px">${escapeHtml(range)}</span>
    </div>`;
  }).join('');
}

function sprintCatalogRowsExcludingCurrent(rows, currentKey) {
  const list = Array.isArray(rows) ? rows.filter(row => (row?.key || '') !== currentKey) : [];
  return sprintCatalogRows(list, currentKey);
}

function renderSprintTree(payload) {
  const sprint = payload?.sprint || {};
  const catalog = payload?.catalog || {};
  const activeExpanded = state.sprintTreeExpandedScopes.has('active');
  const upcomingExpanded = state.sprintTreeExpandedScopes.has('upcoming');
  const archiveExpanded = state.sprintTreeExpandedScopes.has('archive');
  const activeBuckets = sprintBucketGroups(payload);
  const currentKey = sprint.key || '';
  const activeRows = sprintCatalogRowsExcludingCurrent(catalog.active, currentKey);
  const upcomingRows = sprintCatalogRows(catalog.upcoming, currentKey);
  const archiveRows = sprintCatalogRows(catalog.archived, currentKey);
  const sprintKey = escapeHtml(sprint.key || 'Active Sprint');
  const sprintName = escapeHtml(sprint.name || sprint.title || sprint.key || 'Current Sprint');
  const sprintRange = sprintFormatRange(sprint?.start_date || sprint?.startDate || sprint?.start, sprint?.end_date || sprint?.endDate || sprint?.end);

  const bucketHtml = !payload
    ? `<div class="content-placeholder" style="padding:10px 12px;margin:6px 0 0;color:var(--fg-dim)">Loading…</div>`
    : activeBuckets.map(bucket => {
        const rows = bucket.items.map(item => actions.renderSprintItemRow(item, state.sprintSelectedKey)).join('');
        const dotColor = escapeHtml(getStatusColor(bucket.key));
        return `<div class="sprint-tree-bucket">
      <div class="sprint-bucket-header">
        <span class="sprint-bucket-label">${escapeHtml(bucket.label)}</span>
        <span class="sprint-bucket-meta">
          <span class="sprint-bucket-count">${bucket.items.length}</span>
          <span class="sprint-bucket-dot" style="background:${dotColor}"></span>
        </span>
      </div>
      ${rows ? `<div class="sprint-item-list" style="padding-left:16px">${rows}</div>` : '<div class="content-placeholder" style="padding:10px 12px;margin:6px 0 0">No items in this bucket.</div>'}
    </div>`;
      }).join('');

  const activeBody = activeExpanded
       ? `<div class="sprint-tree-active-body">
         ${activeRows ? `<div class="sprint-item-list" style="padding-left:16px;margin-bottom:6px">${activeRows}</div>` : ''}
         <div class="sprint-item-row" style="cursor:default">
           <span class="sprint-item-key">${sprintKey}</span>
           <span class="sprint-item-title" title="${sprintName}">${sprintName}</span>
         </div>
         <div style="font-size:11px;color:var(--fg-dim);padding:0 4px 6px">${escapeHtml(sprintRange)}</div>
         ${bucketHtml}
       </div>`
    : `<div class="content-placeholder" style="padding:10px 12px;margin:6px 0 0">Active sprint collapsed.</div>`;

  const upcomingBody = upcomingExpanded
    ? (upcomingRows
        ? `<div class="sprint-item-list" style="padding-left:16px;margin:6px 0 0">${upcomingRows}</div>`
        : '<div class="content-placeholder" style="padding:10px 12px;margin:6px 0 0">No upcoming sprints.</div>')
    : '';
  const archiveBody = archiveExpanded
    ? (archiveRows
        ? `<div class="sprint-item-list" style="padding-left:16px;margin:6px 0 0">${archiveRows}</div>`
        : '<div class="content-placeholder" style="padding:10px 12px;margin:6px 0 0">No archived sprints.</div>')
    : '';

  return `
    <div class="sidebar-section-header">Sprint</div>
    <div class="sprint-tree">
      <div class="tree-node tree-node-flat tree-node-sprint" data-sprint-toggle-scope="active" role="button" tabindex="0">
        <span class="tree-arrow">${activeExpanded ? '▼' : '▶'}</span>
        <span class="sprint-item-key">Active Sprint</span>
        <span style="margin-left:auto;color:var(--fg-dim)">${sprintTreeItemCount(payload)}</span>
      </div>
      ${activeBody}
      <div class="tree-node tree-node-flat tree-node-sprint" data-sprint-toggle-scope="upcoming" role="button" tabindex="0">
        <span class="tree-arrow">${upcomingExpanded ? '▼' : '▶'}</span>
        <span class="sprint-item-key">Upcoming Sprint</span>
      </div>
      ${upcomingBody}
      <div class="tree-node tree-node-flat tree-node-sprint" data-sprint-toggle-scope="archive" role="button" tabindex="0">
        <span class="tree-arrow">${archiveExpanded ? '▼' : '▶'}</span>
        <span class="sprint-item-key">Archived Sprints</span>
      </div>
      ${archiveBody}
    </div>`;
}

export { ACTIVE_SPRINT_CATEGORIES, SPRINT_BUCKET_LABELS, SPRINT_BUCKET_MAP, SPRINT_TAB_DISPLAY_NAMES, getSprintBucketForStatus, isActiveSprintStatus, renderScopeSnapshot, renderSprintTree, sprintBacklogGroups, sprintBacklogItems, sprintBucketGroups, sprintCapacityStats, sprintCatalogRows, sprintCatalogRowsExcludingCurrent, sprintFindBacklogItem, sprintFormatRange, sprintItemLabel, sprintItemStatus, sprintKeyListToEntities, sprintRecentChanges, sprintSummaryCard, sprintTreeItemCount };
