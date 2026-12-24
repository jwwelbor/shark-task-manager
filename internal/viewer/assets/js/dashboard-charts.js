'use strict';
import { escapeHtml, getStatusColor, isTerminalStatus, normalizeToHex } from './utils.js';
import { state } from './state.js';
import { navigateToEntity, renderActiveTransitions, renderFeatureProgress, renderStaleEntities, renderStatusBreakdown } from './dashboard-core.js';

/**
 * Builds an SVG donut chart from a by_status array.
 * Uses the stroke-dasharray + rotation technique: each segment is a full circle
 * with only a portion of the circumference visible, rotated to its starting angle.
 * @param {Array<{status:string, count:number, color:string}>} byStatus
 * @param {number} size - SVG size in px (default 100)
 * @returns {string} SVG HTML string, or '' if no data
 */
function buildDonutChart(byStatus, size = 100) {
  if (!Array.isArray(byStatus)) return '';
  const total = byStatus.reduce((sum, s) => sum + (s.count || 0), 0);
  if (total === 0) return '';

  const strokeW = Math.max(12, Math.round(size * 0.14));
  const r = (size - strokeW - 2) / 2;
  const cx = size / 2;
  const cy = size / 2;
  const C = 2 * Math.PI * r;

  // Background track
  let svg = `<circle cx="${cx}" cy="${cy}" r="${r}" fill="none" stroke="var(--bg-3)" stroke-width="${strokeW}"/>`;

  let cumDeg = 0;
  for (const s of byStatus) {
    if (!s.count) continue;
    const pct = s.count / total;
    const dash = pct * C;
    const gap = C - dash;
    const hex = normalizeToHex(s.color || getStatusColor(s.status || ''));
    // Rotate so each segment starts right after the previous one.
    // stroke-dashoffset C/4 positions the first dash at 12 o'clock.
    svg += `<circle cx="${cx}" cy="${cy}" r="${r}" fill="none" stroke="${escapeHtml(hex)}" stroke-width="${strokeW}" stroke-dasharray="${dash.toFixed(2)} ${gap.toFixed(2)}" stroke-dashoffset="${(C / 4).toFixed(2)}" transform="rotate(${cumDeg} ${cx} ${cy})" stroke-linecap="butt"/>`;
    cumDeg += pct * 360;
  }

  // Center total label
  const fontSize = Math.max(10, Math.round(size * 0.18));
  svg += `<text x="${cx}" y="${cy}" text-anchor="middle" dominant-baseline="middle" fill="var(--fg)" font-size="${fontSize}px" font-weight="700" font-family="system-ui,sans-serif">${total}</text>`;

  return `<svg width="${size}" height="${size}" viewBox="0 0 ${size} ${size}">${svg}</svg>`;
}

/**
 * Renders the Entity Charts section.
 * One donut chart per entity type (epics, features, tasks, bugs, tech debt, ideas, change cards)
 * plus an overall "All Entities" chart showing type distribution.
 * @param {string} [epicKey] - Optional. When provided, builds charts from treeData for that epic.
 * @returns {string} HTML string, or '' if no data
 */
function renderEntityCharts(epicKey) {
  // Epic-scoped path: derive counts from treeData
  if (epicKey) {
    const epic = (state.treeData || []).find(e => e.key === epicKey);
    if (!epic) return '';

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

    const epicTypeConfigs = [
      { label: 'Epics',    byStatus: toByStatus(epicCounts),    overallColor: '#4d4dbb' },
      { label: 'Features', byStatus: toByStatus(featureCounts), overallColor: '#22a362' },
      { label: 'Tasks',    byStatus: toByStatus(taskCounts),    overallColor: '#e7b30e' },
    ];

    // Build "Active Entities" slice for epic scope
    const overallByStatus = [];
    for (const tc of epicTypeConfigs) {
      const active = tc.byStatus
        .filter(s => !isTerminalStatus(s.status || ''))
        .reduce((sum, s) => sum + (s.count || 0), 0);
      if (active > 0) {
        overallByStatus.push({ status: tc.label, count: active, color: tc.overallColor });
      }
    }

    let cells = '';

    if (overallByStatus.length > 0) {
      const chartSvg = buildDonutChart(overallByStatus, 100);
      if (chartSvg) {
        let legend = '';
        for (const s of overallByStatus) {
          const hex = normalizeToHex(s.color);
          legend += `<div class="chart-legend-item">
            <span class="chart-legend-dot" style="background:${escapeHtml(hex)}"></span>
            <span>${escapeHtml(s.status)}</span>
            <span class="chart-legend-count">${s.count}</span>
          </div>`;
        }
        cells += `<div class="chart-cell">
          <div class="chart-title">Active Entities</div>
          ${chartSvg}
          <div class="chart-legend">${legend}</div>
        </div>`;
      }
    }

    for (const tc of epicTypeConfigs) {
      if (!tc.byStatus || tc.byStatus.length === 0) continue;
      const chartSvg = buildDonutChart(tc.byStatus, 100);
      if (!chartSvg) continue;
      let legend = '';
      for (const s of tc.byStatus) {
        if (!s.count) continue;
        const hex = normalizeToHex(s.color || getStatusColor(s.status || ''));
        legend += `<div class="chart-legend-item">
          <span class="chart-legend-dot" style="background:${escapeHtml(hex)}"></span>
          <span>${escapeHtml((s.status || '').replace(/_/g, ' '))}</span>
          <span class="chart-legend-count">${s.count}</span>
        </div>`;
      }
      cells += `<div class="chart-cell">
        <div class="chart-title">${escapeHtml(tc.label)}</div>
        ${chartSvg}
        <div class="chart-legend">${legend}</div>
      </div>`;
    }

    if (!cells) return '';
    return `<div class="charts-grid">${cells}</div>`;
  }

  // Project-wide path (unchanged)
  if (!state.summaryData) return '';

  const typeConfigs = [
    { label: 'Epics',        data: state.summaryData.epics,        overallColor: '#4d4dbb' },
    { label: 'Features',     data: state.summaryData.features,     overallColor: '#22a362' },
    { label: 'Tasks',        data: state.summaryData.tasks,        overallColor: '#e7b30e' },
    { label: 'Bugs',         data: state.summaryData.bugs,         overallColor: '#c0392b' },
    { label: 'Tech Debt',    data: state.summaryData.tech_debts,   overallColor: '#f97316' },
    { label: 'Ideas',        data: state.summaryData.ideas,        overallColor: '#60a5fa' },
    { label: 'Change Cards', data: state.summaryData.change_cards, overallColor: '#8c4dbb' },
  ];

  // Helper: compute active (non-terminal) count for an entity type's by_status array.
  function activeCount(byStatus) {
    if (!Array.isArray(byStatus)) return 0;
    return byStatus
      .filter(s => !isTerminalStatus(s.status || '') && (s.phase || '') !== 'done')
      .reduce((sum, s) => sum + (s.count || 0), 0);
  }

  // Build "All Entities" slice list: one slice per type (active counts only)
  const overallByStatus = [];
  for (const tc of typeConfigs) {
    if (!tc.data) continue;
    const active = activeCount(tc.data.by_status);
    if (active > 0) {
      overallByStatus.push({ status: tc.label, count: active, color: tc.overallColor });
    }
  }

  let cells = '';

  // Overall chart (active counts)
  if (overallByStatus.length > 0) {
    const chartSvg = buildDonutChart(overallByStatus, 100);
    if (chartSvg) {
      let legend = '';
      for (const s of overallByStatus) {
        const hex = normalizeToHex(s.color);
        legend += `<div class="chart-legend-item">
          <span class="chart-legend-dot" style="background:${escapeHtml(hex)}"></span>
          <span>${escapeHtml(s.status)}</span>
          <span class="chart-legend-count">${s.count}</span>
        </div>`;
      }
      cells += `<div class="chart-cell">
        <div class="chart-title">Active Entities</div>
        ${chartSvg}
        <div class="chart-legend">${legend}</div>
      </div>`;
    }
  }

  // Per-type charts
  for (const tc of typeConfigs) {
    if (!tc.data || !Array.isArray(tc.data.by_status) || tc.data.total === 0) continue;
    const chartSvg = buildDonutChart(tc.data.by_status, 100);
    if (!chartSvg) continue;
    let legend = '';
    for (const s of tc.data.by_status) {
      if (!s.count) continue;
      const hex = normalizeToHex(s.color || getStatusColor(s.status || ''));
      legend += `<div class="chart-legend-item">
        <span class="chart-legend-dot" style="background:${escapeHtml(hex)}"></span>
        <span>${escapeHtml((s.status || '').replace(/_/g, ' '))}</span>
        <span class="chart-legend-count">${s.count}</span>
      </div>`;
    }
    cells += `<div class="chart-cell">
      <div class="chart-title">${escapeHtml(tc.label)}</div>
      ${chartSvg}
      <div class="chart-legend">${legend}</div>
    </div>`;
  }

  if (!cells) return '';
  return `<div class="charts-grid">${cells}</div>`;
}

/**
 * Renders the Dashboard view (State 2).
 * Orchestrates 4 sections:
 *   1. Status Breakdown (Task 4)
 *   2. Feature Progress (Task 4)
 *   3. Active Transitions (Task 5)
 *   4. Stale Entities (Task 5)
 */
function renderDashboard() {
  const content = document.getElementById('content');

  const chartsHtml = renderEntityCharts();

  const html = `
    ${chartsHtml ? `<div class="dashboard-section">
      <div class="dashboard-section-title">Entity Charts</div>
      ${chartsHtml}
    </div>` : ''}
    <div class="dashboard-section">
      <div class="dashboard-section-title">Status Overview</div>
      ${renderStatusBreakdown()}
    </div>
    <div class="dashboard-section">
      <div class="dashboard-section-title">Feature Progress</div>
      ${renderFeatureProgress()}
    </div>
    <div class="dashboard-section">
      <div class="dashboard-section-title">Recent Activity</div>
      ${renderActiveTransitions()}
    </div>
    <div class="dashboard-section">
      <div class="dashboard-section-title">Stale Entities</div>
      ${renderStaleEntities()}
    </div>
  `;

  content.innerHTML = html;

  // Wire click handlers for feature keys → navigateToEntity
  content.querySelectorAll('[data-navigate-key]').forEach(el => {
    el.addEventListener('click', () => {
      const key = el.getAttribute('data-navigate-key');
      if (key) navigateToEntity(key);
    });
  });
}

/**
 * Renders the epic-scoped dashboard inside an entity-view pane.
 * Mirrors renderDashboard() but passes epicKey to each section for client-side filtering.
 * No new fetch() calls — uses existing treeData and recentActivity.
 * @param {string} epicKey
 * @param {HTMLElement} paneEl
 */
function renderEpicDashboardPane(epicKey, paneEl) {
  const chartsHtml = renderEntityCharts(epicKey);
  paneEl.innerHTML = `
    ${chartsHtml ? `<div class="dashboard-section">
      <div class="dashboard-section-title">Entity Charts</div>
      ${chartsHtml}
    </div>` : ''}
    <div class="dashboard-section">
      <div class="dashboard-section-title">Status Overview</div>
      ${renderStatusBreakdown(epicKey)}
    </div>
    <div class="dashboard-section">
      <div class="dashboard-section-title">Feature Progress</div>
      ${renderFeatureProgress(epicKey)}
    </div>
    <div class="dashboard-section">
      <div class="dashboard-section-title">Recent Activity</div>
      ${renderActiveTransitions(epicKey)}
    </div>
    <div class="dashboard-section">
      <div class="dashboard-section-title">Stale Entities</div>
      ${renderStaleEntities(epicKey)}
    </div>
  `;

  // Reuse existing delegation for [data-navigate-key]
  paneEl.querySelectorAll('[data-navigate-key]').forEach(el => {
    el.addEventListener('click', () => {
      const k = el.getAttribute('data-navigate-key');
      if (k) navigateToEntity(k);
    });
  });
}

export { buildDonutChart, renderDashboard, renderEntityCharts, renderEpicDashboardPane };
