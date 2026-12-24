'use strict';
import { daysSince, escapeHtml, formatDateTime, formatDuration, getContrastColor, getStatusColor, isTerminalStatus, normalizeToHex } from './utils.js';
import { actions, state } from './state.js';
import { findEntityByKey } from './entity-properties.js';

// ============================================================
// === DASHBOARD ===
// ============================================================

/**
 * Navigates to an entity by key: expands ancestor nodes in the sidebar tree,
 * sets selectedKey, switches to entity_view, renders, and scrolls into view.
 * No-op if key is not found in treeData (logs warning).
 * @param {string} key - entity key (e.g. "E07", "E07-F01", "E07-F01-001")
 */
function navigateToEntity(key, fromSprint) {
  if (!key) return;
  state.cameFromSprint = !!fromSprint;

  // Determine entity type and expand ancestors
  // Epic: E## — just expand the epic itself
  // Feature: E##-F## or F## — expand parent epic + the feature
  // Task: E##-F##-### or T-E##-F##-### — expand parent epic + parent feature
  // Bug: B### — flat list, no expansion needed
  if (Array.isArray(state.treeData)) {
    let found = false;
    for (const epic of state.treeData) {
      if (epic.key === key) {
        // It's an epic — expand it
        state.expandedEpics.add(epic.key);
        found = true;
        break;
      }
      const features = Array.isArray(epic.features) ? epic.features : [];
      for (const feature of features) {
        if (feature.key === key) {
          // It's a feature — expand parent epic + the feature
          state.expandedEpics.add(epic.key);
          state.expandedFeatures.add(feature.key);
          found = true;
          break;
        }
        const tasks = Array.isArray(feature.tasks) ? feature.tasks : [];
        for (const task of tasks) {
          if (task.key === key) {
            // It's a task — expand parent epic + parent feature
            state.expandedEpics.add(epic.key);
            state.expandedFeatures.add(feature.key);
            found = true;
            break;
          }
        }
        if (found) break;
      }
      if (found) break;
    }
    if (!found) {
      console.warn('[navigateToEntity] key not found in treeData:', key);
    }
  }

  state.selectedKey = key;
  // Default to Overview tab for all entity types (E27-F09; replaces E27-F08 epic→dashboard branching)
  state.entityViewTab = 'overview';
  state.appState = 'entity_view';
  actions.pushNavState();
  actions.render();
  actions.scrollSidebarToKey(key);
}

/**
 * Renders the Status Breakdown section.
 * Grid of cards — one per entity type that has items.
 * Data source: summaryData.{epics,features,tasks,bugs,tech_debts}.status_counts (project-wide),
 * or treeData filtered to epicKey (epic-scoped).
 * @param {string} [epicKey] - Optional. When provided, filters to that epic's entities.
 * @returns {string} HTML string
 */
function renderStatusBreakdown(epicKey) {
  // Epic-scoped path: derive counts from treeData filtered by epicKey
  if (epicKey) {
    const epic = (state.treeData || []).find(e => e.key === epicKey);
    if (!epic) return `<div class="content-placeholder">Epic not found</div>`;

    const featureCounts = {};
    const taskCounts    = {};
    const epicCounts    = {};
    epicCounts[epic.status || 'unknown'] = (epicCounts[epic.status || 'unknown'] || 0) + 1;

    for (const f of (epic.features || [])) {
      const s = f.status || 'unknown';
      featureCounts[s] = (featureCounts[s] || 0) + 1;
      for (const t of (f.tasks || [])) {
        const ts = t.status || 'unknown';
        taskCounts[ts] = (taskCounts[ts] || 0) + 1;
      }
    }

    const toByStatus = obj => Object.entries(obj).map(([status, count]) => ({
      status, count, color: getStatusColor(status),
    }));

    const epicTypes = [
      ['EPICS',    toByStatus(epicCounts)],
      ['FEATURES', toByStatus(featureCounts)],
      ['TASKS',    toByStatus(taskCounts)],
    ];

    let cards = '';
    for (const [label, byStatus] of epicTypes) {
      if (!Array.isArray(byStatus) || byStatus.length === 0) continue;
      const total = byStatus.reduce((sum, s) => sum + (s.count || 0), 0);
      if (total === 0) continue;

      const active = byStatus
        .filter(s => !isTerminalStatus(s.status || ''))
        .reduce((sum, s) => sum + (s.count || 0), 0);
      const activeHtml = (active < total)
        ? `<span class="breakdown-card-active">${active} active</span>`
        : '';

      let badges = '';
      for (const s of byStatus) {
        if (!s.count) continue;
        const color = normalizeToHex(s.color || getStatusColor(s.status));
        const lbl = escapeHtml((s.status || '').replace(/_/g, ' ')) + ' ' + s.count;
        badges += `<span class="status-badge status-badge-sm" style="background:${escapeHtml(color)};color:${getContrastColor(color)}">${lbl}</span>`;
      }

      cards += `
        <div class="breakdown-card">
          <div class="breakdown-card-label">${escapeHtml(label)}</div>
          <div class="breakdown-card-total">${total}${activeHtml}</div>
          <div class="breakdown-badges">${badges}</div>
        </div>`;
    }

    if (!cards) return `<div class="content-placeholder">No entity data available</div>`;
    return `<div class="breakdown-grid">${cards}</div>`;
  }

  // Project-wide path (unchanged)
  if (!state.summaryData) {
    return `<div class="content-placeholder">Failed to load status data</div>`;
  }

  // Entity types to display: [label, byStatus array]
  // API returns by_status as [{status, count, color, phase, progress_weight}, ...]
  const entityTypes = [
    ['EPICS',        state.summaryData?.epics?.by_status],
    ['FEATURES',     state.summaryData?.features?.by_status],
    ['TASKS',        state.summaryData?.tasks?.by_status],
    ['BUGS',         state.summaryData?.bugs?.by_status],
    ['TECH DEBT',    state.summaryData?.tech_debts?.by_status],
    ['IDEAS',        state.summaryData?.ideas?.by_status],
    ['CHANGE CARDS', state.summaryData?.change_cards?.by_status],
  ];

  let cards = '';
  for (const [label, byStatus] of entityTypes) {
    if (!Array.isArray(byStatus) || byStatus.length === 0) continue;

    const total = byStatus.reduce((sum, s) => sum + (s.count || 0), 0);
    if (total === 0) continue;

    // Active = non-terminal statuses (exclude completed, cancelled, done, etc.)
    const active = byStatus
      .filter(s => !isTerminalStatus(s.status || '') && (s.phase || '') !== 'done')
      .reduce((sum, s) => sum + (s.count || 0), 0);
    const activeHtml = (active < total)
      ? `<span class="breakdown-card-active">${active} active</span>`
      : '';

    let badges = '';
    for (const s of byStatus) {
      if (!s.count) continue;
      const color = normalizeToHex(s.color || getStatusColor(s.status));
      const label2 = escapeHtml((s.status || '').replace(/_/g, ' ')) + ' ' + s.count;
      badges += `<span class="status-badge status-badge-sm" style="background:${escapeHtml(color)};color:${getContrastColor(color)}">${label2}</span>`;
    }

    cards += `
      <div class="breakdown-card">
        <div class="breakdown-card-label">${escapeHtml(label)}</div>
        <div class="breakdown-card-total">${total}${activeHtml}</div>
        <div class="breakdown-badges">${badges}</div>
      </div>`;
  }

  if (!cards) {
    return `<div class="content-placeholder">No entity data available</div>`;
  }

  return `<div class="breakdown-grid">${cards}</div>`;
}

/**
 * Renders the Feature Progress section.
 * List of features with horizontal progress bars derived from treeData task counts.
 * @param {string} [epicKey] - Optional. When provided, filters to that epic's features only.
 * @returns {string} HTML string
 */
function renderFeatureProgress(epicKey) {
  const epics = epicKey
    ? (state.treeData || []).filter(e => e.key === epicKey)
    : (state.treeData || []);

  if (epics.length === 0) {
    return `<div class="content-placeholder">No features found</div>`;
  }

  let rows = '';
  for (const epic of epics) {
    const features = Array.isArray(epic.features) ? epic.features : [];
    for (const feature of features) {
      const featureKey = feature.key || '';
      const tasks = Array.isArray(feature.tasks) ? feature.tasks : [];
      const total = tasks.length;
      const completed = tasks.filter(t => t.status === 'completed' || t.status === 'done').length;
      const pct = total > 0 ? Math.round((completed / total) * 100) : 0;
      const pctStr = pct + '%';

      rows += `
        <div class="progress-row">
          <span class="progress-key" data-navigate-key="${escapeHtml(featureKey)}">${escapeHtml(featureKey)}</span>
          <span class="progress-title">${escapeHtml(feature.title || '')}</span>
          <div class="progress-bar-wrap">
            <div class="progress-bar-fill" style="width:${pct}%;background:var(--accent)"></div>
          </div>
          <span class="progress-pct">${pctStr}</span>
        </div>`;
    }
  }

  if (!rows) {
    return `<div class="content-placeholder">No features found</div>`;
  }

  return `<div class="progress-list">${rows}</div>`;
}

/**
 * Renders the Active Transitions section.
 * Shows the last 25 transitions from recentActivity, newest first.
 * Each row: date, key (clickable), from-badge → to-badge, note, optional Open button.
 * @param {string} [epicKey] - Optional. When provided, filters to transitions for entities in that epic.
 * @returns {string} HTML string
 */
function renderActiveTransitions(epicKey) {
  if (!state.recentActivity || state.recentActivity.length === 0) {
    return `<div class="content-placeholder">No recent transitions</div>`;
  }

  let filteredActivity = state.recentActivity;
  if (epicKey) {
    // Build membership set from treeData: epic key + its features + its tasks
    const epic = (state.treeData || []).find(e => e.key === epicKey);
    const keys = new Set();
    if (epic) {
      keys.add(epic.key);
      for (const f of (epic.features || [])) {
        keys.add(f.key);
        for (const t of (f.tasks || [])) keys.add(t.key);
      }
    }
    filteredActivity = state.recentActivity.filter(r => keys.has(r.key));
  }

  if (filteredActivity.length === 0) {
    return `<div class="content-placeholder">No recent transitions</div>`;
  }

  // recentActivity is already sorted newest-first by the API; take up to 25
  const rows = filteredActivity.slice(0, 25);

  let html = '<table class="activity-table"><tbody>';
  for (let i = 0; i < rows.length; i++) {
    const rec         = rows[i];
    const key         = rec.key        || '';
    const fromStatus  = rec.from_status || '';
    const toStatus    = rec.to_status   || '';
    const note        = rec.note        || '';
    const changedAt   = rec.changed_at  || '';

    const dateStr     = escapeHtml(formatDateTime(changedAt));
    const keyHtml     = `<span class="activity-key" data-navigate-key="${escapeHtml(key)}">${escapeHtml(key)}</span>`;

    const fromColor   = getStatusColor(fromStatus);
    const fromLabel   = escapeHtml(fromStatus.replace(/_/g, ' '));
    const fromBadge   = fromStatus
      ? `<span class="status-badge status-badge-sm" style="background:${escapeHtml(fromColor)};color:${getContrastColor(fromColor)}">${fromLabel}</span>`
      : '';

    const toColor     = getStatusColor(toStatus);
    const toLabel     = escapeHtml(toStatus.replace(/_/g, ' '));
    const toBadge     = `<span class="status-badge status-badge-sm" style="background:${escapeHtml(toColor)};color:${getContrastColor(toColor)}">${toLabel}</span>`;

    // Duration: find the previous transition for this same entity key.
    // If none exists in the activity log, fall back to the entity's created_at.
    let duration = '—';
    const tCurr = new Date(changedAt);
    let prevActivityTs = '';
    for (let j = i + 1; j < filteredActivity.length; j++) {
      if (filteredActivity[j].key === key) {
        prevActivityTs = filteredActivity[j].changed_at || '';
        break;
      }
    }
    const prevTs = prevActivityTs || (findEntityByKey(key)?.created_at || '');
    if (prevTs) {
      const tPrev = new Date(prevTs);
      if (!isNaN(tCurr) && !isNaN(tPrev) && tCurr >= tPrev) {
        duration = formatDuration(tCurr - tPrev);
      }
    }
    const durationCell = duration === '—' ? '—' : `for ${duration}`;

    const noteTd = note
      ? `<td class="activity-note" title="${escapeHtml(note)}">${escapeHtml(note)}</td>`
      : '<td></td>';

    html += `
      <tr>
        <td class="activity-date">${dateStr}</td>
        <td>${keyHtml}</td>
        <td class="activity-badge-cell">${fromBadge}</td>
        <td class="activity-duration">${durationCell}</td>
        <td class="activity-arrow">\u2192</td>
        <td class="activity-badge-cell">${toBadge}</td>
        ${noteTd}
      </tr>`;
  }
  html += '</tbody></table>';
  return html;
}

/**
 * Renders the Stale Entities section.
 * Client-side filter: entities not in a terminal status whose updated_at is > 7 days ago.
 * Sorted by staleness descending (oldest first = most days since update at top).
 * @param {string} [epicKey] - Optional. When provided, filters to entities in that epic only.
 * @returns {string} HTML string
 */
function renderStaleEntities(epicKey) {
  /** @type {Array<{key:string, status:string, title:string, updated_at:string, days:number}>} */
  const stale = [];

  // Walk treeData: epics → features. Guard with ?. on updated_at per spec.
  const epics = epicKey
    ? (state.treeData || []).filter(e => e.key === epicKey)
    : (state.treeData || []);
  for (const epic of epics) {
    if (epic?.updated_at && !isTerminalStatus(epic.status || '')) {
      const days = daysSince(epic.updated_at);
      if (days > 7) {
        stale.push({
          key:        epic.key || '',
          status:     epic.status || '',
          title:      epic.title || '',
          updated_at: epic.updated_at,
          days,
        });
      }
    }

    const features = Array.isArray(epic?.features) ? epic.features : [];
    for (const feature of features) {
      if (feature?.updated_at && !isTerminalStatus(feature.status || '')) {
        const days = daysSince(feature.updated_at);
        if (days > 7) {
          stale.push({
            key:        feature.key || '',
            status:     feature.status || '',
            title:      feature.title || '',
            updated_at: feature.updated_at,
            days,
          });
        }
      }

      const tasks = Array.isArray(feature?.tasks) ? feature.tasks : [];
      for (const task of tasks) {
        if (task?.updated_at && !isTerminalStatus(task.status || '')) {
          const days = daysSince(task.updated_at);
          if (days > 7) {
            stale.push({
              key:        task.key || '',
              status:     task.status || '',
              title:      task.title || '',
              updated_at: task.updated_at,
              days,
            });
          }
        }
      }
    }
  }

  if (!epicKey) {
    const techDebts = Array.isArray(state.hierarchyData?.tech_debts) ? state.hierarchyData.tech_debts : [];
    for (const td of techDebts) {
      if (td?.updated_at && !isTerminalStatus(td.status || '')) {
        const days = daysSince(td.updated_at);
        if (days > 7) {
          stale.push({
            key:        td.key || '',
            status:     td.status || '',
            title:      td.title || '',
            updated_at: td.updated_at,
            days,
          });
        }
      }
    }
  }

  if (stale.length === 0) {
    return `<div class="content-placeholder">No stale entities found</div>`;
  }

  // Sort descending by days (oldest first = highest daysSince at top)
  stale.sort((a, b) => b.days - a.days);

  let html = '<table class="activity-table"><tbody>';
  for (const item of stale) {
    const color    = getStatusColor(item.status);
    const label    = escapeHtml(item.status.replace(/_/g, ' '));
    const badge    = `<span class="status-badge status-badge-sm" style="background:${escapeHtml(color)};color:${getContrastColor(color)}">${label}</span>`;
    const keyHtml  = `<span class="activity-key" data-navigate-key="${escapeHtml(item.key)}">${escapeHtml(item.key)}</span>`;
    const daysText = escapeHtml(item.days + ' days ago');

    html += `
      <tr>
        <td>${keyHtml}</td>
        <td>${badge}</td>
        <td class="activity-note">${escapeHtml(item.title)}</td>
        <td class="activity-date">${daysText}</td>
      </tr>`;
  }
  html += '</tbody></table>';
  return html;
}

export { navigateToEntity, renderActiveTransitions, renderFeatureProgress, renderStaleEntities, renderStatusBreakdown };
