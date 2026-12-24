'use strict';
import { escapeHtml, formatDateTime, getContrastColor, getStatusColor } from './utils.js';
import { actions, state } from './state.js';
import { apiGetHistory, apiGetRelatedDocs, fetchSprintOverview } from './api-core.js';
import { findEntityByKey, renderPropertiesPanel } from './entity-properties.js';
import { openDocumentByPath } from './overview-data.js';
import { getSprintBucketForStatus, isActiveSprintStatus, renderScopeSnapshot, sprintBacklogGroups, sprintBacklogItems, sprintCapacityStats, sprintFindBacklogItem, sprintFormatRange, sprintItemStatus, sprintRecentChanges, sprintSummaryCard } from './sprint-data.js';
import { renderSprintBacklogSection } from './sprint-plan-report.js';

/**
 * Returns the CSS class suffix for a capacity indicator based on the
 * allocated/total ratio. Thresholds (AC-T3):
 *   >100% = OVER, 85–100% = HIGH, <85% = OK.
 * When total is 0, returns 'ok' to avoid division-by-zero.
 */
function capacityIndicatorLevel(allocated, total) {
  if (!total || total <= 0) return 'ok';
  const pct = (allocated / total) * 100;
  if (pct > 100) return 'over';
  if (pct >= 85) return 'high';
  return 'ok';
}

/**
 * Renders the two-column health zone for the Sprint Overview tab.
 * Left panel: per-agent Capacity rows with OK/HIGH/OVER indicator and
 *             failing Readiness factors.
 * Right panel: Blockers enumerated with days-blocked age and unsized-item
 *              warning count.
 *
 * All data is read from payload.capacity, payload.readiness, and
 * payload.backlog.groups — no additional fetch (AC-T1).
 * Blocked item rows call selectSprintItem(key) on click (AC-T2).
 */
function renderSprintHealthColumns(payload) {
  // --- Left panel: Capacity by Agent Type ---
  const capacityRows = Array.isArray(payload?.capacity) ? payload.capacity : [];
  const capacityRowsHtmlStr = capacityRows.length
    ? capacityRows.map(row => {
        const agent = escapeHtml(row.agent_type || 'unassigned');
        const allocated = Number(row.allocated_points || 0);
        const total = Number(row.capacity_points || 0);
        const level = capacityIndicatorLevel(allocated, total);
        const levelLabel = level.toUpperCase();
        const pct = total > 0 ? Math.round((allocated / total) * 100) : 0;
        return `<div class="sprint-item-row" style="cursor:default">
          <span class="sprint-item-key">${agent}</span>
          <span class="sprint-item-title">${escapeHtml(String(allocated))} / ${escapeHtml(String(total))} pts (${escapeHtml(String(pct))}%)</span>
          <span class="capacity-indicator capacity-indicator-${level}">${levelLabel}</span>
        </div>`;
      }).join('')
    : '<div class="content-placeholder">No capacity data available.</div>';

  // Failing readiness factors: score < max_score
  const readiness = payload?.readiness || {};
  const factors = Array.isArray(readiness.factors) ? readiness.factors : [];
  const failingFactors = factors.filter(f => (f.score || 0) < (f.max_score || 0));
  const failingHtml = failingFactors.length
    ? failingFactors.map(f => {
        return `<div class="sprint-item-row" style="cursor:default">
          <span class="sprint-item-key" style="color:var(--accent)">${escapeHtml(f.name || '')}</span>
          <span class="sprint-item-title" style="color:var(--fg-muted)">${escapeHtml(f.detail || '')} (${escapeHtml(String(f.score || 0))}/${escapeHtml(String(f.max_score || 0))})</span>
        </div>`;
      }).join('')
    : '<div class="content-placeholder" style="font-size:12px">All readiness factors passing.</div>';

  // --- Right panel: Blockers/Risks ---
  // Find blocked items from backlog groups
  const blockedItems = sprintBacklogGroups(payload)
    .filter(group => getSprintBucketForStatus(group?.status_category || '') === 'blocked')
    .flatMap(group => Array.isArray(group.items) ? group.items : []);

  const blockerRowsHtml = blockedItems.length
    ? blockedItems.map(item => {
        const key = escapeHtml(item.key || '');
        const title = escapeHtml(item.title || item.key || '');
        const daysBlocked = item.days_blocked != null
          ? ` · ${escapeHtml(String(item.days_blocked))}d blocked`
          : '';
        return `<div class="sprint-item-row" role="button" tabindex="0" data-sprint-item-key="${key}">
          <span class="sprint-item-key">${key}</span>
          <span class="sprint-item-title" title="${title}">${title}</span>
          <span style="font-size:11px;color:var(--accent)">${escapeHtml(daysBlocked)}</span>
        </div>`;
      }).join('')
    : '<div class="content-placeholder">No blocked items.</div>';

  // Unsized item warning count from readiness data (capacity rows don't carry unsized_assigned)
  const unsizedCount = Array.isArray(payload?.readiness?.unsized_entities) ? payload.readiness.unsized_entities.length : 0;
  const unsizedWarning = unsizedCount > 0
    ? `<div style="margin-top:8px;padding:6px 8px;background:rgba(236,153,75,0.12);border-radius:4px;font-size:12px;color:#f6ad55">⚠️ ${escapeHtml(String(unsizedCount))} item${unsizedCount !== 1 ? 's' : ''} unsized</div>`
    : '';

  return `
    <div class="sprint-health-columns">
      <section class="ov-section">
        <div class="ov-section-header">Capacity by Agent Type</div>
        <div class="sprint-item-list">${capacityRowsHtmlStr}</div>
        ${failingFactors.length ? `<div class="ov-section-header" style="margin-top:12px">Readiness Factors</div><div class="sprint-item-list">${failingHtml}</div>` : ''}
      </section>
      <section class="ov-section">
        <div class="ov-section-header">Blockers / Risks</div>
        <div class="sprint-item-list">${blockerRowsHtml}</div>
        ${unsizedWarning}
      </section>
    </div>`;
}

function renderSprintOverview(payload) {
  const sprint = payload?.sprint || {};
  const readiness = payload?.readiness || {};
  const capacity = sprintCapacityStats(payload?.capacity || []);
  const backlogItems = sprintBacklogItems(payload);
  const blockedCount = sprintBacklogGroups(payload)
    .filter(group => getSprintBucketForStatus(group?.status_category || '') === 'blocked')
    .reduce((acc, group) => acc + (Array.isArray(group.items) ? group.items.length : 0), 0);
  const activeCount = sprintBacklogGroups(payload)
    .filter(group => isActiveSprintStatus(group?.status_category || ''))
    .reduce((acc, group) => acc + (Array.isArray(group.items) ? group.items.length : 0), 0);
  const sprintName = escapeHtml(sprint.name || sprint.title || sprint.key || 'Current Sprint');
  const keyLabel = escapeHtml(sprint.key || '');
  const dateLabel = sprintFormatRange(sprint?.start_date || sprint?.startDate || sprint?.start, sprint?.end_date || sprint?.endDate || sprint?.end);
  const summaryLabel = payload?.summary
    ? `Velocity ${escapeHtml(String(payload.summary.velocity_this_sprint ?? '—'))} · Completed ${escapeHtml(String(payload.summary.completed_count ?? '—'))}`
    : 'Read-first operational view';

  const metrics = `
    <div class="sprint-metric-grid">
      ${sprintSummaryCard('Readiness', `<span class="status-badge status-badge-sm" style="background:${escapeHtml(getStatusColor(readiness.overall_score >= 80 ? 'completed' : readiness.overall_score >= 60 ? 'in_progress' : 'blocked'))};color:${getContrastColor(getStatusColor(readiness.overall_score >= 80 ? 'completed' : readiness.overall_score >= 60 ? 'in_progress' : 'blocked'))}">${escapeHtml(String(readiness.overall_score ?? 0))}</span>`, 'Overall readiness score')}
      ${sprintSummaryCard('Capacity', `${escapeHtml(String(capacity.pressure || 0))}%`, `${escapeHtml(String(capacity.allocated.toFixed ? capacity.allocated.toFixed(1) : capacity.allocated))} allocated / ${escapeHtml(String(capacity.capacity.toFixed ? capacity.capacity.toFixed(1) : capacity.capacity))} capacity`)}
      ${sprintSummaryCard('Blocked', escapeHtml(String(blockedCount)), 'Items blocked in the current sprint')}
      ${sprintSummaryCard('Active', escapeHtml(String(activeCount)), 'Items currently in active workflow states')}
    </div>`;

  const changes = sprintRecentChanges(payload);
  const changesHtml = changes.length
    ? changes.map(entry => {
        const ts = formatDateTime(entry.changed_at || entry.created_at || entry.timestamp || '');
        const key = escapeHtml(entry.entity_key || entry.key || '');
        const from = escapeHtml((entry.from_status || entry.from || '').replace(/_/g, ' '));
        const to = escapeHtml((entry.to_status || entry.to || '').replace(/_/g, ' '));
        return `<div class="sprint-item-row" role="button" tabindex="0" data-sprint-item-key="${key}">
          <span class="sprint-item-key">${escapeHtml(ts)}</span>
          <span class="status-badge status-badge-sm" style="background:${escapeHtml(getStatusColor(entry.to_status || entry.to || ''))};color:${escapeHtml(getContrastColor(getStatusColor(entry.to_status || entry.to || '')))}">${to || 'changed'}</span>
          <span class="sprint-item-title" title="${key}">${key} ${from ? `· ${from}` : ''}</span>
        </div>`;
      }).join('')
    : '<div class="content-placeholder">No recent sprint changes yet.</div>';

  return `
    <div class="sprint-overview-grid">
      <section class="sprint-hero">
        <div class="sprint-hero-title">${sprintName}</div>
        <div class="sprint-hero-meta">
          ${keyLabel ? `<span class="header-pill">${keyLabel}</span>` : ''}
          <span>${dateLabel}</span>
          <span>${escapeHtml(summaryLabel)}</span>
        </div>
      </section>
      <section>${metrics}</section>
      <section>${renderSprintHealthColumns(payload)}</section>
      <section class="ov-section">
        <div class="ov-section-header">Sprint Backlog</div>
        ${renderSprintBacklogSection(payload, state.sprintSelectedKey)}
      </section>
      <section class="ov-section">
        <div class="ov-section-header">Recent Changes</div>
        <div class="sprint-item-list">${changesHtml}</div>
      </section>
      ${payload?.summary ? `<section class="ov-section">
        <div class="ov-section-header">Sprint Summary</div>
        <div class="sprint-item-list">
          <div class="sprint-item-row" style="cursor:default">
            <span class="sprint-item-key">Planned</span>
            <span class="sprint-item-title">${escapeHtml(String(payload.summary.planned_count ?? 0))} items · ${escapeHtml(String(payload.summary.planned_size ?? 0))} size</span>
          </div>
          <div class="sprint-item-row" style="cursor:default">
            <span class="sprint-item-key">Completed</span>
            <span class="sprint-item-title">${escapeHtml(String(payload.summary.completed_count ?? 0))} items · ${escapeHtml(String(payload.summary.completed_size ?? 0))} size</span>
          </div>
          <div class="sprint-item-row" style="cursor:default">
            <span class="sprint-item-key">Velocity</span>
            <span class="sprint-item-title">${escapeHtml(String(payload.summary.velocity_this_sprint ?? 0))} this sprint · ${escapeHtml(String(payload.summary.trailing_avg_velocity ?? 0))} trailing avg</span>
          </div>
        </div>
      </section>` : ''}
      ${renderScopeSnapshot(backlogItems)}
    </div>`;
}

function renderSprintDetailDrawer(key, payload) {
  if (!key) {
    return `<div class="content-placeholder">Select a sprint item to inspect status, history, related work, and the entity view jump-back path.</div>`;
  }

  const entity = findEntityByKey(key);
  const item = sprintFindBacklogItem(payload, key);
  const status = sprintItemStatus(item || entity);
  const statusColor = getStatusColor(status);
  const drawerTitle = entity ? escapeHtml(entity.title || entity.key || key) : escapeHtml(key);
  const drawerKey = escapeHtml(key);
  const extraRows = [];
  if (item?.agent_type)       extraRows.push(`<div class="props-label">Agent</div><div class="props-value">${escapeHtml(item.agent_type)}</div>`);
  if (item?.priority != null) extraRows.push(`<div class="props-label">Priority</div><div class="props-value">${escapeHtml(String(item.priority))}</div>`);
  if (item?.days_blocked != null) extraRows.push(`<div class="props-label">Days Blocked</div><div class="props-value">${escapeHtml(String(item.days_blocked))}</div>`);

  return `
    <div class="sprint-drawer-panel history-drawer" data-sprint-drawer-for="${drawerKey}">
      <div class="sprint-drawer-title">${drawerTitle}</div>
      <div class="sprint-drawer-subtitle">${drawerKey}</div>
      ${entity ? renderPropertiesPanel(entity, extraRows) : '<div class="content-placeholder">Entity details unavailable.</div>'}
      <div class="ov-section" id="sprint-history-section">
        <div class="ov-section-header">Status History</div>
        <div class="content-placeholder">Loading history…</div>
      </div>
      <div class="ov-section" id="sprint-related-section">
        <div class="ov-section-header">Related Work</div>
        <div class="content-placeholder">Loading related work…</div>
      </div>
      <div class="sprint-drawer-actions">
        <button class="header-btn" id="sprint-spec-btn">Spec</button>
        <button class="header-btn header-btn-accent" id="sprint-open-entity-btn">Open Entity View</button>
      </div>
    </div>`;
}

async function loadSprintDetailDrawer(key) {
  if (!key) return;
  const historyEl = document.getElementById('sprint-history-section');
  const relatedEl = document.getElementById('sprint-related-section');

  if (historyEl) {
    historyEl.innerHTML = `<div class="ov-section-header">Status History</div><div class="content-placeholder">Loading history…</div>`;
  }
  if (relatedEl) {
    relatedEl.innerHTML = `<div class="ov-section-header">Related Work</div><div class="content-placeholder">Loading related work…</div>`;
  }

  const [historyResp, relatedResp] = await Promise.all([
    apiGetHistory(key),
    apiGetRelatedDocs(key),
  ]);

  if (historyEl) {
    const history = Array.isArray(historyResp?.records) ? historyResp.records : [];
    if (!history.length) {
      historyEl.innerHTML = `<div class="ov-section-header">Status History</div><div class="content-placeholder">No transition history found.</div>`;
    } else {
      const rows = [...history].sort((a, b) => {
        const ta = a.changed_at || a.created_at || a.timestamp || '';
        const tb = b.changed_at || b.created_at || b.timestamp || '';
        return tb.localeCompare(ta);
      }).map(entry => {
        const from = entry.from_status || entry.from || '';
        const to = entry.to_status || entry.to || '';
        const ts = escapeHtml(formatDateTime(entry.changed_at || entry.created_at || entry.timestamp || ''));
        const fromColor = getStatusColor(from);
        const toColor = getStatusColor(to);
        return `<div class="history-row">
          <span class="history-ts">${ts}</span>
          <span class="status-badge status-badge-sm" style="background:${escapeHtml(fromColor)};color:${escapeHtml(getContrastColor(fromColor))}">${escapeHtml(from.replace(/_/g, ' '))}</span>
          <span class="status-badge status-badge-sm" style="background:${escapeHtml(toColor)};color:${escapeHtml(getContrastColor(toColor))}">${escapeHtml(to.replace(/_/g, ' '))}</span>
          <span class="history-note">${escapeHtml(entry.note || entry.reason || '')}</span>
        </div>`;
      }).join('');
      historyEl.innerHTML = `<div class="ov-section-header">Status History</div>${rows}`;
    }
  }

  if (relatedEl) {
    const docs = Array.isArray(relatedResp?.docs) ? relatedResp.docs : [];
    if (!docs.length) {
      relatedEl.innerHTML = `<div class="ov-section-header">Related Work</div><div class="content-placeholder">No related work found.</div>`;
    } else {
      const rows = docs.map(doc => {
        const path = escapeHtml(doc.file_path || '');
        return `<div class="reldoc-row">
          <span class="reldoc-path" title="${path}">${path}</span>
          <button class="reldoc-open" data-doc-path="${path}">open</button>
        </div>`;
      }).join('');
      relatedEl.innerHTML = `<div class="ov-section-header">Related Work</div>${rows}`;
      relatedEl.querySelectorAll('.reldoc-open').forEach(btn => {
        btn.addEventListener('click', () => {
          const p = btn.getAttribute('data-doc-path');
          if (p) openDocumentByPath(p);
        });
      });
    }
  }
}

function ensureSprintOverviewLoaded() {
  if (state.sprintOverviewLoading || state.sprintOverviewLoaded) {
    return;
  }
  state.sprintOverviewLoading = true;
  state.sprintOverviewError = null;
  const key = state.sprintOverviewData?.sprint?.key || '';
  fetchSprintOverview(key).then(result => {
    state.sprintOverviewLoading = false;
    state.sprintOverviewLoaded = true;
    state.sprintOverviewData = result;
    if (!result) {
      state.sprintOverviewError = 'failed to load sprint overview';
    } else if (!state.sprintSelectedKey) {
      const firstItem = sprintBacklogItems(result)[0];
      state.sprintSelectedKey = firstItem?.key || null;
      if (!state.selectedKey && state.sprintSelectedKey) {
        state.selectedKey = state.sprintSelectedKey;
      }
    }
    actions.renderSprintMode();
    actions.renderSidebar();
  }).catch(() => {
    state.sprintOverviewLoading = false;
    state.sprintOverviewLoaded = true;
    state.sprintOverviewError = 'failed to load sprint overview';
    actions.renderSprintMode();
    actions.renderSidebar();
  });
}

export { capacityIndicatorLevel, ensureSprintOverviewLoaded, loadSprintDetailDrawer, renderSprintDetailDrawer, renderSprintHealthColumns, renderSprintOverview };
