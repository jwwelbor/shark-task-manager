'use strict';
import { escapeHtml, getContrastColor, getStatusColor, isCancelledStatus } from './utils.js';
import { actions } from './state.js';
import { findEntityByKey } from './entity-properties.js';
import { actionItems, collectEpicTasks, countByStatus, loadNotesInto, loadRelatedDocsInto, notesPlaceholder, ovStatusBadge, relatedDocsPlaceholder, sectionShell, sortedStatuses, weightedProgress, workBreakdown } from './overview-data.js';

/**
 * Renders a single dependency row entry.
 * Resolved entities get a clickable span with data-navigate-key, tabindex, and role.
 * Unresolved keys get plain mono text with a dim "(unresolved)" suffix.
 * AC-T3: unresolved keys render as plain mono text with no click handler.
 * AC-T4: resolved clickable entries have tabindex="0" and role="button".
 * @param {{key: string, entity: Object|null}} item
 * @returns {string} HTML string
 */
function renderDepRow(item) {
  const k = escapeHtml(item.key);
  if (item.entity) {
    return `<div style="margin:3px 0;font-size:13px">` +
      `<span role="button" tabindex="0" data-navigate-key="${k}" ` +
      `style="font-family:var(--font-mono,monospace);color:var(--accent);cursor:pointer;font-size:12px">${k}</span>` +
      `</div>`;
  }
  return `<div style="margin:3px 0;font-size:13px">` +
    `<span style="font-family:var(--font-mono,monospace);font-size:12px">${k}</span>` +
    `<span style="font-size:11px;color:var(--fg-dim)"> (unresolved)</span>` +
    `</div>`;
}

/**
 * Renders the Dependencies section for the Task Overview pane.
 * Shows three groups: Depends On, Blocked By, Blocks.
 * Blocked By carries a red left-border accent even when empty (AC-T2).
 * Uses findEntityByKey to resolve keys — no network call (AC-T1).
 * REQ-F-009, AC-009.1–AC-009.5.
 * @param {Object} task - task entity object from treeData
 * @returns {string} HTML string for the section
 */
function renderDependencyBlockSection(task) {
  const resolve = keys => (Array.isArray(keys) ? keys : []).map(k => ({ key: k, entity: findEntityByKey(k) }));
  const groups = [
    { label: 'Depends On', items: resolve(task.depends_on_keys) },
    { label: 'Blocked By', items: resolve(task.blocked_by_keys), accent: true },
    { label: 'Blocks',     items: resolve(task.blocks_keys) },
  ];
  const groupHtml = g => `
    <div class="dep-group${g.accent ? ' dep-group-accent' : ''}">
      <div class="dep-label">${escapeHtml(g.label)}</div>
      ${g.items.length
        ? g.items.map(renderDepRow).join('')
        : `<div class="dep-empty">(none)</div>`}
    </div>`;
  return sectionShell('Dependencies', groups.map(groupHtml).join(''));
}

// --- Epic Overview section renderers (REQ-F-004, REQ-F-005, REQ-F-008) ---

/**
 * Renders the Feature Status Rollup section for epic Overview.
 * REQ-F-004: horizontal row of colored pills, one per distinct feature status.
 * AC-004.1: renders only on epic Overview.
 * AC-004.4: zero-count statuses are omitted.
 * AC-004.5: pill order follows workflow phase ordering.
 */
function renderFeatureRollupSection(epic) {
  const features = epic.features || [];
  const counts = countByStatus(features);
  const occupied = Object.keys(counts).filter(s => counts[s] > 0);
  if (occupied.length === 0) {
    return sectionShell('Features in Status', '<span style="color:var(--fg-dim);font-size:12px">No features</span>');
  }
  const ordered = sortedStatuses(occupied);
  const pills = ordered.map(s => {
    const c = getStatusColor(s);
    const n = counts[s];
    return `<span class="rollup-pill" style="background:${escapeHtml(c)};color:${getContrastColor(c)}" title="${escapeHtml(s)}">
      ● ${escapeHtml(s.replace(/_/g,' '))} ${n}
    </span>`;
  }).join('');
  return sectionShell('Features in Status', `<div class="rollup-row">${pills}</div>`);
}

/**
 * Renders the Task Status Rollup section with segmented progress bar.
 * REQ-F-005: row of colored pills + 100%-wide 8px bar + weighted-progress percentage.
 * AC-005.2: empty entity shows dim "No tasks" placeholder.
 * AC-005.3: label uses weightedProgress helper.
 */
function renderTaskRollupSection(tasks) {
  const counts = countByStatus(tasks);
  const total = tasks.length;

  if (total === 0) {
    return sectionShell('Tasks in Status', '<span style="color:var(--fg-dim);font-size:12px">No tasks</span>');
  }

  const occupied = Object.keys(counts).filter(s => counts[s] > 0);
  const ordered = sortedStatuses(occupied);
  const pct = weightedProgress(counts, total);

  // Rollup pills
  const pills = ordered.map(s => {
    const c = getStatusColor(s);
    const n = counts[s];
    return `<span class="rollup-pill" style="background:${escapeHtml(c)};color:${getContrastColor(c)}" title="${escapeHtml(s)}">
      ● ${escapeHtml(s.replace(/_/g,' '))} ${n}
    </span>`;
  }).join('');

  // Segmented progress bar
  const segments = ordered.map(s => {
    const c = getStatusColor(s);
    const w = ((counts[s] / total) * 100).toFixed(2);
    return `<div class="seg-bar-segment" style="width:${w}%;background:${escapeHtml(c)}" title="${escapeHtml(s)}: ${counts[s]}"></div>`;
  }).join('');

  const bodyHtml = `
    <div class="rollup-row">${pills}</div>
    <div class="seg-bar-row">
      <div class="seg-bar" style="flex:1">${segments}</div>
      <span class="seg-bar-label">${pct}%</span>
    </div>`;

  return sectionShell('Tasks in Status', bodyHtml);
}

/**
 * Renders the Features table for epic Overview.
 * REQ-F-008: KEY · TITLE · STATUS BADGE · PROGRESS BAR columns.
 * AC-008.1: KEY cells carry data-navigate-key and .clickable class.
 * AC-008.2: TITLE cells truncated via CSS; full title in title attribute.
 * AC-008.4: body scrolls inside max-height: 420px when >10 rows; header sticky.
 */
function renderFeaturesTableSection(epic) {
  const features = epic.features || [];
  if (features.length === 0) {
    return sectionShell('Features', '<span style="color:var(--fg-dim);font-size:12px">No features</span>');
  }

  const rows = features.map(f => {
    const key = escapeHtml(f.key || '');
    const title = escapeHtml(f.title || f.key || '');
    const pct = typeof f.progress_pct === 'number' ? f.progress_pct : 0;
    const badge = ovStatusBadge(f.status || 'unknown');
    const barColor = 'var(--accent)';
    // Cancelled takes priority over completed (AC-001.4): check isCancelledStatus first.
    let rowClass = '';
    if (isCancelledStatus(f.status))           rowClass = ' class="entity-cancelled"';
    else if ((f.status || '') === 'completed') rowClass = ' class="entity-completed"';
    return `<tr${rowClass}>
      <td><span class="clickable" role="button" tabindex="0" data-navigate-key="${key}">${key}</span></td>
      <td style="max-width:200px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${title}">${title}</td>
      <td>${badge}</td>
      <td style="min-width:80px">
        <div style="height:6px;border-radius:3px;background:var(--bg-3);overflow:hidden">
          <div style="height:100%;width:${pct}%;background:${barColor};border-radius:3px"></div>
        </div>
      </td>
    </tr>`;
  }).join('');

  const scrollClass = features.length > 10 ? ' ov-table-scroll' : '';
  const tableHtml = `
    <div class="${scrollClass.trim() || ''}">
      <table class="ov-table">
        <thead><tr>
          <th>KEY</th><th>TITLE</th><th>STATUS</th><th>PROGRESS</th>
        </tr></thead>
        <tbody>${rows}</tbody>
      </table>
    </div>`;

  return sectionShell('Features', tableHtml);
}

// --- Feature Overview section renderers (REQ-F-006, REQ-F-007, REQ-F-008) ---

/**
 * Renders the Work Breakdown section for feature Overview.
 * REQ-F-006: three labelled rows — Agent / Human / QA Team — each with a mini bar.
 * AC-006.1: counts derived from responsibility field of each task's status in workflowMeta.
 * AC-006.2: bar width = count / max(1, total_for_all_three_rows) * 100%.
 * AC-006.3: hidden when all three counts are zero.
 * AC-006.4: only rendered for feature Overview.
 * @param {Array} tasks - array of task objects from treeData (feature.tasks)
 * @returns {string} HTML string or null when all counts are zero
 */
function renderWorkBreakdownSection(tasks) {
  const bd = workBreakdown(tasks);
  const maxCount = Math.max(1, bd.agent + bd.human + bd.qa_team);
  // AC-006.3: return null (omit) when all three counts are zero
  if (bd.agent === 0 && bd.human === 0 && bd.qa_team === 0) return null;

  const rows = [
    { label: 'Agent',   count: bd.agent },
    { label: 'Human',   count: bd.human },
    { label: 'QA Team', count: bd.qa_team },
  ].map(r => {
    const pct = (r.count / maxCount * 100).toFixed(2);
    return `<div class="wb-row">
      <span class="wb-label">${escapeHtml(r.label)}</span>
      <div class="wb-bar"><div class="wb-bar-fill" style="width:${pct}%"></div></div>
      <span class="wb-count">${r.count}</span>
    </div>`;
  }).join('');

  return sectionShell('Work Breakdown', rows);
}

/**
 * Renders the Action Items section for feature Overview.
 * REQ-F-007: list of tasks in statuses whose blocks_feature === true.
 * AC-007.1: filter uses blocks_feature flag — never hardcoded status names.
 * AC-007.2: each row shows a status badge, clickable key (data-navigate-key), and truncated title.
 * AC-007.3: rows ordered by status phase, then execution_order, then key.
 * AC-007.4: section omitted when no tasks match blocks_feature.
 * @param {Array} tasks - array of task objects
 * @returns {string} HTML string or null when no blocking tasks
 */
function renderActionItemsSection(tasks) {
  const items = actionItems(tasks);
  // AC-007.4: omit section entirely when no blocking tasks
  if (items.length === 0) return null;

  const rows = items.map(t => {
    const key = escapeHtml(t.key || '');
    const title = escapeHtml(t.title || t.key || '');
    const badge = ovStatusBadge(t.status || 'unknown');
    return `<div class="action-item-row">
      ${badge}
      <span class="clickable" role="button" tabindex="0" data-navigate-key="${key}"
        style="font-family:var(--font-mono,monospace);font-size:12px">${key}</span>
      <span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:12px"
        title="${title}">${title}</span>
    </div>`;
  }).join('');

  return sectionShell('Action Items', rows);
}

/**
 * Renders the Tasks table for feature Overview.
 * REQ-F-008 (feature): KEY · TITLE · STATUS BADGE · ORDER columns.
 * AC-008.1: KEY cells carry data-navigate-key and .clickable class.
 * AC-008.2: TITLE cells truncated via CSS; full title in title attribute.
 * AC-008.3: uses ov-table CSS; rows have bottom-border dividers; hover bg-3.
 * AC-008.4: body scrolls inside max-height: 420px when >10 rows; header sticky.
 * AC-T4: ORDER column reflects execution_order from treeData.
 * @param {object} feature - feature entity object from treeData
 * @returns {string} HTML string
 */
function renderTasksTableSection(feature) {
  const tasks = feature.tasks || [];
  if (tasks.length === 0) {
    return sectionShell('Tasks', '<span style="color:var(--fg-dim);font-size:12px">No tasks</span>');
  }

  const rows = tasks.map(t => {
    const key = escapeHtml(t.key || '');
    const title = escapeHtml(t.title || t.key || '');
    const badge = ovStatusBadge(t.status || 'unknown');
    const order = t.execution_order != null ? t.execution_order : '';
    // Cancelled takes priority over completed (AC-001.4): check isCancelledStatus first.
    let rowClass = '';
    if (isCancelledStatus(t.status))           rowClass = ' class="entity-cancelled"';
    else if ((t.status || '') === 'completed') rowClass = ' class="entity-completed"';
    return `<tr${rowClass}>
      <td><span class="clickable" role="button" tabindex="0" data-navigate-key="${key}">${key}</span></td>
      <td style="max-width:200px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${title}">${title}</td>
      <td>${badge}</td>
      <td style="text-align:right;color:var(--fg-dim);font-size:12px">${escapeHtml(String(order))}</td>
    </tr>`;
  }).join('');

  const scrollClass = tasks.length > 10 ? 'ov-table-scroll' : '';
  const tableHtml = `
    <div class="${scrollClass}">
      <table class="ov-table">
        <thead><tr>
          <th>KEY</th><th>TITLE</th><th>STATUS</th><th style="text-align:right">ORDER</th>
        </tr></thead>
        <tbody>${rows}</tbody>
      </table>
    </div>`;

  return sectionShell('Tasks', tableHtml);
}

/**
 * Dispatches to entity-type-specific overview renderers.
 * Overview is the default tab for epic/feature/task (AC-001.1).
 * Bug/change-card/idea entities are coerced to 'info' before reaching here.
 *
 * @param {object} entity - the entity object from treeData
 * @param {HTMLElement} paneEl - the content pane element to populate
 */
function renderOverviewPane(entity, paneEl) {
  if (!paneEl) return;
  if (!entity) {
    paneEl.innerHTML = `<div class="content-placeholder">Entity not found.</div>`;
    return;
  }

  const sections = [];
  switch (entity.type) {
    case 'epic':
      sections.push(notesPlaceholder(entity.key));
      sections.push(renderFeatureRollupSection(entity));
      sections.push(renderTaskRollupSection(collectEpicTasks(entity)));
      sections.push(renderFeaturesTableSection(entity));
      sections.push(relatedDocsPlaceholder(entity.key));
      break;
    case 'feature':
      sections.push(notesPlaceholder(entity.key));
      sections.push(renderTaskRollupSection(entity.tasks || []));
      sections.push(renderWorkBreakdownSection(entity.tasks || []));
      sections.push(renderActionItemsSection(entity.tasks || []));
      sections.push(renderTasksTableSection(entity));
      sections.push(relatedDocsPlaceholder(entity.key));
      break;
    case 'task':
      sections.push(notesPlaceholder(entity.key));
      sections.push(renderDependencyBlockSection(entity));
      sections.push(relatedDocsPlaceholder(entity.key));
      break;
    default:
      paneEl.innerHTML = `<div class="content-placeholder">Overview not available for this entity type.</div>`;
      return;
  }

  paneEl.innerHTML = `<div class="overview-pane overview-${escapeHtml(entity.type)}">${sections.filter(Boolean).join('')}</div>`;

  // Wire click delegation for [data-navigate-key] elements (feature rows, task rows, dep links)
  paneEl.querySelectorAll('[data-navigate-key]').forEach(el => {
    el.addEventListener('click', () => {
      const k = el.getAttribute('data-navigate-key');
      if (k) actions.navigateToEntity(k);
    });
  });

  // Fire async notes + docs fetches into their placeholder divs (AC-010.7, AC-011.4)
  loadNotesInto(paneEl.querySelector(`[data-notes-for="${entity.key}"]`), entity.key);
  loadRelatedDocsInto(paneEl.querySelector(`[data-docs-for="${entity.key}"]`), entity.key);
}

export { renderActionItemsSection, renderDepRow, renderDependencyBlockSection, renderFeatureRollupSection, renderFeaturesTableSection, renderOverviewPane, renderTaskRollupSection, renderTasksTableSection, renderWorkBreakdownSection };
