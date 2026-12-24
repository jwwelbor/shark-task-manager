'use strict';
import { escapeHtml, formatDate, getContrastColor, getStatusColor } from './utils.js';
import { state } from './state.js';

/**
 * Finds an entity in treeData by key.
 * Walks epics → features → tasks recursively.
 * @param {string} key - entity key to find
 * @returns {Object|null} entity object or null if not found
 */
function findEntityByKey(key) {
  const hierarchyData = state.hierarchyData;
  if (!key || !Array.isArray(state.treeData)) return null;

  for (const epic of state.treeData) {
    if (epic.key === key) return Object.assign({ type: 'epic' }, epic);

    const features = Array.isArray(epic.features) ? epic.features : [];
    for (const feature of features) {
      if (feature.key === key) return Object.assign({ type: 'feature', parent: epic.key }, feature);

      const tasks = Array.isArray(feature.tasks) ? feature.tasks : [];
      for (const task of tasks) {
        if (task.key === key) return Object.assign({ type: 'task', parent: feature.key }, task);
      }
    }
  }

  // Also search flat sections (bugs, change_cards, tech_debts, ideas) from hierarchy
  if (hierarchyData) {
    const flatLists = [
      ['bug',         hierarchyData.bugs],
      ['change_card', hierarchyData.change_cards],
      ['tech_debt',   hierarchyData.tech_debts],
      ['idea',        hierarchyData.ideas],
      ['question',    hierarchyData.questions],
    ];
    for (const [type, items] of flatLists) {
      if (!Array.isArray(items)) continue;
      for (const item of items) {
        const k = item.key || String(item.id || '');
        if (k === key) return Object.assign({ type }, item);
      }
    }
  }

  return null;
}

/**
 * Maps internal tab IDs to human-readable display names for the breadcrumb.
 * Used by renderBreadcrumb to append the active tab as the last segment.
 * T-E27-F09-012.
 */

/**
 * Renders the entity metadata properties panel.
 * 2-column CSS grid: label | value.
 * Omits fields that are null/undefined.
 * @param {Object} entity - entity object from treeData / flat list
 * @returns {string} HTML string
 */
/**
 * Pushes a label+value row into the rows array.
 * Omits the row if valueHtml is null, undefined, or empty string (AC-003.7).
 * @param {string[]} rows
 * @param {string} label
 * @param {string|null|undefined} valueHtml
 */
function pushRow(rows, label, valueHtml) {
  if (valueHtml === null || valueHtml === undefined || valueHtml === '') return;
  rows.push(`<div class="props-label">${escapeHtml(label)}</div><div class="props-value">${valueHtml}</div>`);
}

/**
 * Returns a monospace-styled HTML span for a value, or null if falsy.
 * @param {string|null|undefined} v
 * @returns {string|null}
 */
function monoCell(v) {
  return v ? `<span class="mono">${escapeHtml(v)}</span>` : null;
}

/**
 * Returns a status badge HTML string, or null if status is falsy.
 * @param {string|null|undefined} s
 * @returns {string|null}
 */
function statusBadgeCell(s) {
  if (!s) return null;
  const c = getStatusColor(s);
  return `<span class="status-badge" style="background:${escapeHtml(c)};color:${getContrastColor(c)}">${escapeHtml(s.replace(/_/g,' '))}</span>`;
}

// ----- E27-F11: size badge helpers -----

/** Canonical t-shirt size labels. Mirrors internal/models/size.go:25. */
const SIZE_LABELS = { 1: 'XS', 2: 'S', 3: 'M', 5: 'L', 8: 'XL', 13: 'XXL' };

/**
 * Returns the t-shirt label for a canonical size integer, or the raw integer
 * as a string for non-canonical values (REQ-F-007 defensive fallback).
 * Returns '' for null/undefined.
 * @param {number|null|undefined} n
 * @returns {string}
 */
function formatSizeLabel(n) {
  if (n == null) return '';
  return SIZE_LABELS[n] || String(n);
}

/**
 * Builds a small size badge HTML span, or '' when size is absent (AC-T1).
 * All values are run through escapeHtml for XSS safety (AC-T4).
 * @param {number|null|undefined} size
 * @returns {string}
 */
function buildSizeBadgeHtml(size) {
  if (size == null) return '';
  const label = formatSizeLabel(size);
  return `<span class="size-badge" title="size ${escapeHtml(String(size))}">${escapeHtml(label)}</span>`;
}

/**
 * Appends epic-specific fields to the rows array. (AC-003.1)
 * @param {string[]} rows
 * @param {Object} e - epic entity
 */
function appendEpicFields(rows, e) {
  if (e.priority != null)       pushRow(rows, 'Priority',       String(e.priority));
  if (e.business_value != null) pushRow(rows, 'Business Value', String(e.business_value));
  if (e.progress_pct != null)   pushRow(rows, 'Progress',       e.progress_pct + '%');
  if (e.phase)                  pushRow(rows, 'Phase',          escapeHtml(e.phase));
  if (e.approval_backlog_count) pushRow(rows, 'Approval Backlog', String(e.approval_backlog_count));
  if (e.feature_status_rollup && typeof e.feature_status_rollup === 'object') {
    const chips = Object.entries(e.feature_status_rollup).map(([s, n]) => {
      const c = getStatusColor(s);
      return `<span class="status-badge status-badge-sm" style="background:${escapeHtml(c)};color:${getContrastColor(c)}">${escapeHtml(s.replace(/_/g,' '))} ${n}</span>`;
    }).join(' ');
    pushRow(rows, 'Feature Rollup', chips || null);
  }
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Appends feature-specific fields to the rows array. (AC-003.2)
 * @param {string[]} rows
 * @param {Object} e - feature entity
 */
function appendFeatureFields(rows, e) {
  if (e.progress_pct != null)   pushRow(rows, 'Progress',           e.progress_pct + '%');
  if (e.execution_order != null) pushRow(rows, 'Execution Order',   String(e.execution_order));
  if (e.phase)                  pushRow(rows, 'Phase',              escapeHtml(e.phase));
  if (e.phase_description)      pushRow(rows, 'Phase Description',  escapeHtml(e.phase_description));
  if (e.display_mode)           pushRow(rows, 'Display Mode',       escapeHtml(e.display_mode));
  if (e.workflow_position && typeof e.workflow_position === 'object') {
    const wp = e.workflow_position;
    if (wp.current_index != null && wp.statuses && wp.statuses.length) {
      pushRow(rows, 'Workflow Position', `${escapeHtml(String(wp.current_index + 1))}/${escapeHtml(String(wp.statuses.length))}`);
    }
  }
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Appends task-specific fields to the rows array. (AC-003.3)
 * @param {string[]} rows
 * @param {Object} e - task entity
 */
function appendTaskFields(rows, e) {
  const agentVal = e.agent_type || e.agent;
  if (agentVal)                     pushRow(rows, 'Agent',              escapeHtml(agentVal));
  if (e.priority != null)           pushRow(rows, 'Priority',           String(e.priority));
  if (e.execution_order != null)    pushRow(rows, 'Execution Order',    String(e.execution_order));
  if (e.completed_at)               pushRow(rows, 'Completed',          escapeHtml(formatDate(e.completed_at)));
  if (e.rejection_count != null)    pushRow(rows, 'Rejection Count',    String(e.rejection_count));
  if (e.verification_status)        pushRow(rows, 'Verification',       escapeHtml(e.verification_status));
  if (e.tests_passed != null)       pushRow(rows, 'Tests Passed',       String(e.tests_passed));
  if (Array.isArray(e.dependencies) && e.dependencies.length) {
    const depHtml = e.dependencies.map(d => `<span class="mono">${escapeHtml(d)}</span>`).join(', ');
    pushRow(rows, 'Dependencies', depHtml);
  } else if (e.dependencies && typeof e.dependencies === 'string' && e.dependencies) {
    pushRow(rows, 'Dependencies', `<span class="mono">${escapeHtml(e.dependencies)}</span>`);
  }
  if (Array.isArray(e.blocked_by) && e.blocked_by.length) {
    pushRow(rows, 'Blocked By', e.blocked_by.map(d => `<span class="mono">${escapeHtml(d)}</span>`).join(', '));
  }
  if (Array.isArray(e.blocks) && e.blocks.length) {
    pushRow(rows, 'Blocks', e.blocks.map(d => `<span class="mono">${escapeHtml(d)}</span>`).join(', '));
  }
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Appends bug-specific fields to the rows array. (AC-003.4)
 * @param {string[]} rows
 * @param {Object} e - bug entity
 */
function appendBugFields(rows, e) {
  if (e.severity)            pushRow(rows, 'Severity',  escapeHtml(e.severity));
  if (e.priority != null)    pushRow(rows, 'Priority',  String(e.priority));
  if (e.assignee)            pushRow(rows, 'Assignee',  escapeHtml(e.assignee));
  if (e.linked_entity_key)   pushRow(rows, 'Linked To', monoCell(e.linked_entity_key));
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Appends change-card-specific fields to the rows array. (AC-003.5)
 * @param {string[]} rows
 * @param {Object} e - change_card entity
 */
function appendChangeCardFields(rows, e) {
  if (e.priority != null)    pushRow(rows, 'Priority',  String(e.priority));
  if (e.assignee)            pushRow(rows, 'Assignee',  escapeHtml(e.assignee));
  if (e.linked_entity_key)   pushRow(rows, 'Linked To', monoCell(e.linked_entity_key));
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Appends tech-debt-specific fields to the rows array.
 * @param {string[]} rows
 * @param {Object} e - tech_debt entity
 */
function appendTechDebtFields(rows, e) {
  if (e.category)         pushRow(rows, 'Category', escapeHtml(e.category));
  if (e.severity)         pushRow(rows, 'Severity', escapeHtml(e.severity));
  if (e.effort_estimate)  pushRow(rows, 'Effort Estimate', escapeHtml(e.effort_estimate));
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Appends idea-specific fields to the rows array. (E27-F11 D5)
 * @param {string[]} rows
 * @param {Object} e - idea entity
 */
function appendIdeaFields(rows, e) {
  if (e.size != null) pushRow(rows, 'Size', escapeHtml(formatSizeLabel(e.size)) + ' (' + escapeHtml(String(e.size)) + ')');
}

/**
 * Renders the orchestrator action collapsible <details> block (AC-003.6).
 * The block defaults to closed (no open attribute).
 * Returns '' if oa is absent or not an object.
 * @param {Object|null|undefined} oa - orchestrator_action object
 * @returns {string} HTML string
 */
function renderOrchestratorDetails(oa) {
  if (!oa || typeof oa !== 'object') return '';
  const innerRows = [];
  if (oa.action)     innerRows.push(`<div class="props-label">${escapeHtml('Action')}</div><div class="props-value">${escapeHtml(oa.action)}</div>`);
  if (oa.agent_type) innerRows.push(`<div class="props-label">${escapeHtml('Agent')}</div><div class="props-value">${escapeHtml(oa.agent_type)}</div>`);
  if (oa.model)      innerRows.push(`<div class="props-label">${escapeHtml('Model')}</div><div class="props-value">${escapeHtml(oa.model)}</div>`);
  if (Array.isArray(oa.skills) && oa.skills.length)
    innerRows.push(`<div class="props-label">${escapeHtml('Skills')}</div><div class="props-value">${oa.skills.map(escapeHtml).join(', ')}</div>`);
  const instr = oa.instruction
    ? `<pre class="orch-instruction" style="white-space:pre-wrap;margin:8px 0 0">${escapeHtml(oa.instruction)}</pre>`
    : '';
  return `
    <details class="orch-action">
      <summary>Orchestrator Action</summary>
      <div class="props-grid" style="margin-top:8px">${innerRows.join('')}</div>
      ${instr}
    </details>`;
}

/**
 * Renders the properties panel for an entity using a dispatch-by-type pattern.
 * Omits fields that are null/undefined/empty (AC-003.7).
 * @param {Object} entity - entity object from treeData / flat list
 * @returns {string} HTML string
 */
function renderPropertiesPanel(entity, extraRows = []) {
  if (!entity) return '';

  // Helper: copy-to-clipboard button (uses data attribute + global delegation handler)
  function copyBtn(value) {
    return `<button class="copy-btn" data-copy-value="${escapeHtml(value)}" title="Copy to clipboard">⎘</button>`;
  }

  const rows = [];

  // Shared base fields
  // Note: Key row removed — key is shown as the blue link above the title (T-E27-F09-011)
  // Note: Parent row removed — parent is shown in the breadcrumb (T-E27-F09-011)
  pushRow(rows, 'Status', statusBadgeCell(entity.status));
  pushRow(rows, 'Type',   entity.type ? escapeHtml(entity.type) : null);

  // Type-specific fields
  switch (entity.type) {
    case 'epic':        appendEpicFields(rows, entity);        break;
    case 'feature':     appendFeatureFields(rows, entity);     break;
    case 'task':        appendTaskFields(rows, entity);        break;
    case 'bug':         appendBugFields(rows, entity);         break;
    case 'change_card': appendChangeCardFields(rows, entity);  break;
    case 'tech_debt':   appendTechDebtFields(rows, entity);    break;
    case 'idea':        appendIdeaFields(rows, entity);        break; // E27-F11 D5
  }

  // Shared trailing timestamps and paths
  if (entity.created_at) pushRow(rows, 'Created', escapeHtml(formatDate(entity.created_at)));
  if (entity.updated_at) pushRow(rows, 'Updated', escapeHtml(formatDate(entity.updated_at)));
  if (entity.file_path)  pushRow(rows, 'File Path',
    `<span style="word-break:break-all">${escapeHtml(entity.file_path)}</span>${copyBtn(entity.file_path)}`);
  if (entity.linked_content_path) pushRow(rows, 'Content Path',
    `<span style="word-break:break-all">${escapeHtml(entity.linked_content_path)}</span>${copyBtn(entity.linked_content_path)}`);

  // Trailing orchestrator-action disclosure (collapsible, outside the grid)
  const orchHtml = renderOrchestratorDetails(entity.orchestrator_action);

  // Status left-border accent (REQ-F-012, AC-012.1–AC-012.3)
  const statusColor = entity.status ? getStatusColor(entity.status) : '';
  const accentStyle = statusColor
    ? ` style="border-left:3px solid ${escapeHtml(statusColor)}" data-status-accent="${escapeHtml(entity.status)}"`
    : '';

  const allRows = rows.concat(extraRows);
  const grid = allRows.length
    ? `<div class="props-grid"${accentStyle}>${allRows.join('')}</div>`
    : '';
  return grid + orchHtml;
}

export { SIZE_LABELS, appendBugFields, appendChangeCardFields, appendEpicFields, appendFeatureFields, appendIdeaFields, appendTaskFields, appendTechDebtFields, buildSizeBadgeHtml, findEntityByKey, formatSizeLabel, monoCell, pushRow, renderOrchestratorDetails, renderPropertiesPanel, statusBadgeCell };
