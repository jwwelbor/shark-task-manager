'use strict';
import { escapeHtml, formatDate } from './utils.js';
import { actions, state } from './state.js';
import { fetchSprintPlan, fetchSprintReport } from './api-core.js';
import { formatSizeLabel } from './entity-properties.js';
import { ovStatusBadge, sectionShell } from './overview-data.js';
import { sprintBacklogGroups, sprintBacklogItems, sprintCapacityStats, sprintItemLabel } from './sprint-data.js';

function sprintPlanItems(payload) {
  const backlog = payload?.backlog;
  if (Array.isArray(backlog)) return backlog;
  if (Array.isArray(backlog?.items)) return backlog.items;
  return [];
}

function sprintPlanMatchesFilters(item, filters) {
  const status = filters?.status || '';
  const agent = filters?.agent || '';
  const assignment = filters?.assignment || '';
  if (status && (item.status || '') !== status) return false;
  if (agent && (item.agent_type || item.agent || '') !== agent) return false;
  if (assignment) {
    const itemAssignment = item.sprint_key || item.assignment_sprint_key || item.assignment || 'unassigned';
    if (assignment === 'unassigned' && itemAssignment !== 'unassigned') return false;
    if (assignment !== 'unassigned' && itemAssignment !== assignment) return false;
  }
  return true;
}

function applySprintPlanFilters(filters) {
  state.sprintPlanFilters = Object.assign({ status: '', agent: '', assignment: '' }, filters || {});
  if (state.sprintViewTab === 'plan') {
    actions.renderSprintModePanels();
  }
}

function toggleSprintPlanSelection(key) {
  if (!key) return;
  if (state.sprintPlanSelection.has(key)) {
    state.sprintPlanSelection.delete(key);
  } else {
    state.sprintPlanSelection.add(key);
  }
  if (state.sprintViewTab === 'plan') {
    actions.renderSprintModePanels();
  }
}

function sprintPlanSelectableCount(items) {
  return items.length;
}

function renderSprintPlan(payload, filters, overviewPayload) {
  const sprint = payload?.sprint || {};
  const items = sprintPlanItems(payload);
  const activeFilters = Object.assign({ status: '', agent: '', assignment: '' }, filters || state.sprintPlanFilters);
  const filtered = items.filter(item => sprintPlanMatchesFilters(item, activeFilters));
  const capacity = sprintCapacityStats(payload?.capacity || []);
  const readiness = payload?.readiness || {};
  const statusOptions = ['', ...new Set(items.map(item => item.status || '').filter(Boolean))];
  const agentOptions = ['', ...new Set(items.map(item => item.agent_type || item.agent || '').filter(Boolean))];
  const assignmentOptions = ['', 'unassigned', ...new Set(items.map(item => item.sprint_key || item.assignment_sprint_key || item.assignment || '').filter(Boolean))];
  const itemRows = filtered.map(item => {
    const key = escapeHtml(item.key || '');
    const title = escapeHtml(item.title || item.key || '');
    const statusBadge = ovStatusBadge(item.status || item.status_category || 'unassigned');
    const checked = state.sprintPlanSelection.has(item.key) ? ' checked' : '';
    const agent = escapeHtml(item.agent_type || item.agent || '');
    const size = item.size != null ? escapeHtml(formatSizeLabel(item.size)) : '—';
    // T-E27-F14-009: use sprint-plan-item-row (5-column grid) and .sprint-item-meta for improved contrast
    return `<div class="sprint-plan-item-row" data-sprint-plan-key="${key}">
      <input type="checkbox" class="sprint-plan-checkbox" data-sprint-plan-select-key="${key}"${checked}>
      ${statusBadge}
      <span class="sprint-item-key">${key}</span>
      <span class="sprint-item-title" title="${title}">${title}</span>
      <span class="sprint-item-meta">${agent || 'unassigned'} · ${size}</span>
    </div>`;
  }).join('');

  const filtersHtml = `
    <div class="sprint-plan-filters">
      <label class="sidebar-filter-inline">Status
        <select id="sprint-plan-status-filter">
          ${statusOptions.map(option => `<option value="${escapeHtml(option)}"${option === activeFilters.status ? ' selected' : ''}>${option ? escapeHtml(option.replace(/_/g, ' ')) : 'All'}</option>`).join('')}
        </select>
      </label>
      <label class="sidebar-filter-inline">Agent
        <select id="sprint-plan-agent-filter">
          ${agentOptions.map(option => `<option value="${escapeHtml(option)}"${option === activeFilters.agent ? ' selected' : ''}>${option ? escapeHtml(option) : 'All'}</option>`).join('')}
        </select>
      </label>
      <label class="sidebar-filter-inline">Assignment
        <select id="sprint-plan-assignment-filter">
          ${assignmentOptions.map(option => `<option value="${escapeHtml(option)}"${option === activeFilters.assignment ? ' selected' : ''}>${option ? escapeHtml(option) : 'All'}</option>`).join('')}
        </select>
      </label>
      <button class="header-btn" id="sprint-plan-clear-filters">Clear</button>
    </div>`;

  const actionCount = state.sprintPlanSelection.size;
  const actionButtons = `
    <div class="sprint-drawer-actions" style="margin-top:0">
      <button class="header-btn header-btn-accent" id="sprint-plan-stage-btn">Stage selected</button>
      <button class="header-btn" id="sprint-plan-remove-btn">Remove selected</button>
      <button class="header-btn" id="sprint-plan-ready-btn">Mark ready</button>
      <span style="align-self:center;color:var(--fg-muted);font-size:12px">${actionCount} selected</span>
    </div>`;

  const itemsHtml = filtered.length
    ? `<div class="sprint-item-list">${itemRows}</div>`
    : '<div class="content-placeholder">No candidate items match the current filters.</div>';

  // Right column: Assigned This Sprint — items from sprintOverviewData (no new fetch).
  const assignedItems = sprintBacklogItems(overviewPayload || null);
  const assignedCount = assignedItems.length;
  const assignedRows = assignedItems.map(item => {
    const key = escapeHtml(item.key || '');
    const title = escapeHtml(item.title || item.key || '');
    const statusBadge = ovStatusBadge(item.status || item.status_category || 'unassigned');
    const agent = escapeHtml(item.agent_type || item.agent || '');
    const size = item.size != null ? escapeHtml(formatSizeLabel(item.size)) : '—';
    // T-E27-F14-009: use sprint-plan-assigned-row (4-column grid, no checkbox) and .sprint-item-meta
    return `<div class="sprint-plan-assigned-row" role="button" tabindex="0" data-sprint-item-key="${key}">
      ${statusBadge}
      <span class="sprint-item-key">${key}</span>
      <span class="sprint-item-title" title="${title}">${title}</span>
      <span class="sprint-item-meta">${agent || 'unassigned'} · ${size}</span>
    </div>`;
  }).join('');
  const assignedHtml = assignedCount
    ? `<div class="sprint-item-list">${assignedRows}</div>`
    : '<div class="content-placeholder">No items assigned to this sprint.</div>';

  return `
    <div class="sprint-overview-grid">
      <section class="sprint-hero">
        <div class="sprint-hero-title">Plan</div>
        <div class="sprint-hero-meta">
          <span>${escapeHtml(sprint.key || 'Current Sprint')}</span>
          <span>Capacity ${escapeHtml(String(capacity.pressure || 0))}%</span>
          <span>Readiness ${escapeHtml(String(readiness.overall_score ?? 0))}</span>
        </div>
      </section>
      <section class="ov-section">
        <div class="ov-section-header">Filters</div>
        ${filtersHtml}
      </section>
      <div class="sprint-plan-columns">
        <section class="ov-section">
          <div class="sprint-plan-col-header">Candidate Backlog</div>
          ${actionButtons}
          ${itemsHtml}
        </section>
        <section class="sprint-plan-col-assigned">
          <div class="sprint-plan-col-header">Assigned This Sprint (${assignedCount})</div>
          ${assignedHtml}
        </section>
      </div>
    </div>`;
}

function renderSprintReport(payload) {
  const sprint = payload?.sprint || {};
  const burndown = payload?.burndown || null;
  const velocity = payload?.velocity || null;
  const summary = payload?.summary || null;
  const burndownRows = burndown?.data_points ? burndown.data_points.slice(0, 8).map(point => {
    const date = escapeHtml(formatDate(point.date));
    const actual = point.actual_remaining == null ? '—' : escapeHtml(String(point.actual_remaining));
    return `<div class="sprint-item-row" style="cursor:default">
      <span class="sprint-item-key">${date}</span>
      <span class="sprint-item-title">ideal ${escapeHtml(String(point.ideal_remaining))} / actual ${actual}</span>
      <span style="font-size:11px;color:var(--fg-dim)">unsized ${escapeHtml(String(point.unsized_remaining || 0))}</span>
    </div>`;
  }).join('') : '';
  const velocityRows = velocity?.sprints ? velocity.sprints.slice(0, 5).map(item => {
    return `<div class="sprint-item-row" style="cursor:default">
      <span class="sprint-item-key">${escapeHtml(item.key || '')}</span>
      <span class="sprint-item-title" title="${escapeHtml(item.name || '')}">${escapeHtml(item.name || '')}</span>
      <span style="font-size:11px;color:var(--fg-dim)">${escapeHtml(String(item.completed_size || 0))} pts</span>
    </div>`;
  }).join('') : '';
  const trend = summary
    ? `<div class="content-placeholder" style="text-align:left">
        Velocity delta: ${escapeHtml(String(summary.velocity_delta ?? 0))}<br>
        Velocity delta pct: ${escapeHtml(String(summary.velocity_delta_pct ?? 0))}<br>
        Carryover entities: ${escapeHtml(String((summary.carryover_entities || []).length))}
      </div>`
    : '<div class="content-placeholder">Trend summary will appear here.</div>';

  return `
    <div class="sprint-overview-grid">
      <section class="sprint-hero">
        <div class="sprint-hero-title">Report</div>
        <div class="sprint-hero-meta">
          <span>${escapeHtml(sprint.key || 'Sprint report')}</span>
          <span>Burndown · Velocity · Trend</span>
        </div>
      </section>
      <section class="ov-section">
        <div class="ov-section-header">Burndown</div>
        ${burndownRows || '<div class="content-placeholder">Burndown data will appear here.</div>'}
      </section>
      <section class="ov-section">
        <div class="ov-section-header">Velocity</div>
        ${velocityRows || '<div class="content-placeholder">Velocity data will appear here.</div>'}
      </section>
      <section class="ov-section">
        <div class="ov-section-header">Trend Summary</div>
        ${trend}
      </section>
    </div>`;
}

function capacityRowsHtml(capacity) {
  const rows = Array.isArray(capacity) ? capacity : [];
  if (!rows.length) {
    return '<div class="content-placeholder">No capacity data available.</div>';
  }
  return `<div class="sprint-item-list">${rows.map(row => {
    const remaining = Number(row.remaining || 0);
    const remainingColor = remaining < 0 ? 'var(--accent)' : 'var(--fg-muted)';
    return `<div class="sprint-item-row" style="cursor:default">
      <span class="sprint-item-key">${escapeHtml(row.agent_type || '')}</span>
      <span class="sprint-item-title">${escapeHtml(String(row.allocated_points || 0))} / ${escapeHtml(String(row.capacity_points || 0))}</span>
      <span style="font-size:11px;color:${remainingColor}">remaining ${escapeHtml(String(remaining))}</span>
    </div>`;
  }).join('')}</div>`;
}

function sprintPlanItemClass(item) {
  return state.sprintPlanSelection.has(item.key) ? ' selected' : '';
}

function ensureSprintPlanLoaded() {
  if (state.sprintPlanLoading || state.sprintPlanLoaded) return;
  state.sprintPlanLoading = true;
  state.sprintPlanError = null;
  const key = state.sprintOverviewData?.sprint?.key || '';
  fetchSprintPlan(key).then(result => {
    state.sprintPlanLoading = false;
    state.sprintPlanLoaded = true;
    state.sprintPlanData = result;
    if (!result) state.sprintPlanError = 'failed to load sprint plan';
    actions.renderSprintMode();
  }).catch(() => {
    state.sprintPlanLoading = false;
    state.sprintPlanLoaded = true;
    state.sprintPlanError = 'failed to load sprint plan';
    actions.renderSprintMode();
  });
}

function ensureSprintReportLoaded() {
  if (state.sprintReportLoading || state.sprintReportLoaded) return;
  state.sprintReportLoading = true;
  state.sprintReportError = null;
  const key = state.sprintOverviewData?.sprint?.key || '';
  fetchSprintReport(key).then(result => {
    state.sprintReportLoading = false;
    state.sprintReportLoaded = true;
    state.sprintReportData = result;
    if (!result) state.sprintReportError = 'failed to load sprint report';
    actions.renderSprintMode();
  }).catch(() => {
    state.sprintReportLoading = false;
    state.sprintReportLoaded = true;
    state.sprintReportError = 'failed to load sprint report';
    actions.renderSprintMode();
  });
}

function toggleSprintTreeNode(scope) {
  if (!scope) return;
  if (state.sprintTreeExpandedScopes.has(scope)) {
    state.sprintTreeExpandedScopes.delete(scope);
  } else {
    state.sprintTreeExpandedScopes.add(scope);
  }
  actions.renderSidebar();
}

function renderSprintItemRow(item, selectedKey) {
  const key = escapeHtml(item?.key || '');
  const title = escapeHtml(sprintItemLabel(item) || item?.key || '');
  const selectedClass = item?.key && item.key === selectedKey ? ' selected' : '';
  return `<div class="sprint-item-row${selectedClass}" role="button" tabindex="0" data-sprint-item-key="${key}">
    <span class="sprint-item-key">${key}</span>
    <span class="sprint-item-title" title="${title}">${title}</span>
  </div>`;
}

function renderSprintBacklogSection(payload, selectedKey) {
  const groups = sprintBacklogGroups(payload);
  if (!groups.length) {
    return sectionShell('Sprint Items', '<span style="color:var(--fg-dim);font-size:12px">No sprint items available.</span>');
  }

  const groupsHtml = groups.map(group => {
    const items = Array.isArray(group.items) ? group.items : [];
    const rows = items.map(item => renderSprintItemRow(item, selectedKey)).join('');
    const countLabel = items.length ? ` <span style="color:var(--fg-dim)">${items.length}</span>` : '';
    return `<div class="ov-section" style="margin-top:0">
      <div class="ov-section-header">${escapeHtml((group.status_category || 'items').replace(/_/g, ' '))}${countLabel}</div>
      <div class="sprint-item-list">${rows || '<div class="content-placeholder">No items in this bucket.</div>'}</div>
    </div>`;
  }).join('');

  return `<div>${groupsHtml}</div>`;
}

export { applySprintPlanFilters, capacityRowsHtml, ensureSprintPlanLoaded, ensureSprintReportLoaded, renderSprintBacklogSection, renderSprintItemRow, renderSprintPlan, renderSprintReport, sprintPlanItemClass, sprintPlanItems, sprintPlanMatchesFilters, sprintPlanSelectableCount, toggleSprintPlanSelection, toggleSprintTreeNode };
