'use strict';

// ============================================================
// SECTION: Status Color Mapping + Utilities
// ============================================================

/**
 * Full status → hex color mapping table.
 * Covers basic statuses + all shark long-form workflow statuses.
 * Unknown statuses fall back to #666666 via getStatusColor().
 */
const STATUS_COLORS = {
  // --- Basic statuses ---
  draft:       '#8c8c8c',  // gray
  todo:        '#4d4dbb',  // blue
  in_progress: '#e7b30e',  // yellow
  open:        '#e7b30e',  // yellow (same as in_progress)
  done:        '#4d4269',  // dark green/purple
  blocked:     '#8c5700',  // dark orange
  cancelled:   '#4b4b36',  // dark gray
  triaged:     '#e7b500',  // yellow
  verified:    '#4d4269',  // dark green (same as done)
  closed:      '#4b4b26',  // dark gray
  wont_fix:    '#4b4b26',  // dark gray
  identified:  '#8c8c8c',  // gray (same as draft)
  confirmed:   '#4d4dbb',  // blue (same as todo)
  proposed:    '#4d4dbb',  // blue
  evaluating:  '#e7b500',  // yellow
  accepted:    '#4d4269',  // dark green
  promoted:    '#8c4dbb',  // purple
  rejected:    '#8c4d6c',  // dark pink
  reopened:    '#e7b500',  // yellow
  approved:    '#4d4269',  // dark green

  // --- Shark long-form workflow statuses ---
  // ready_for_* → blue range (waiting/queued)
  ready_for_development:    '#4d4dbb',
  ready_for_review:         '#4d4dbb',
  ready_for_qa:             '#4d4dbb',
  ready_for_approval:       '#4d4dbb',
  ready_for_research:       '#4d4dbb',
  ready_for_decomposition:  '#4d4dbb',
  ready_for_refinement:     '#4d4dbb',
  ready_for_test_planning:  '#4d4dbb',
  ready_for_task_generation:'#4d4dbb',
  ready_for_task_review:    '#4d4dbb',

  // in_* → yellow range (active work)
  in_development:    '#e7b30e',
  in_review:         '#e7b30e',
  in_qa:             '#e7b30e',
  in_research:       '#e7b30e',
  in_decomposition:  '#e7b30e',
  in_refinement:     '#e7b30e',
  in_test_planning:  '#e7b30e',
  in_task_generation:'#e7b30e',
  in_task_review:    '#e7b30e',

  // in_approval → purple (awaiting human decision)
  in_approval: '#8c4dbb',

  // Additional shark statuses
  on_hold:   '#8c5700',  // dark orange (same as blocked)
  active:    '#e7b30e',  // yellow (same as in_progress)
  completed: '#4d4269',  // dark green (same as done)
};

/**
 * Returns the hex color for a status string.
 * Falls back to #666666 for unknown statuses.
 * @param {string} status
 * @returns {string} hex color
 */
function getStatusColor(status) {
  return STATUS_COLORS[status] || '#666666';
}

/**
 * Returns '#000' or '#fff' for maximum contrast against the given hex background color.
 * Uses relative luminance per WCAG 2.1.
 * @param {string} hex - background color, e.g. '#e7b30e'
 * @returns {string} '#000' (dark text) or '#fff' (light text)
 */
function getContrastColor(hex) {
  // Strip leading '#'
  const h = hex.replace('#', '');
  const r = parseInt(h.substring(0,2), 16) / 255;
  const g = parseInt(h.substring(2,4), 16) / 255;
  const b = parseInt(h.substring(4,6), 16) / 255;
  // sRGB linearization
  const toLinear = c => c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  const L = 0.2126 * toLinear(r) + 0.7152 * toLinear(g) + 0.0722 * toLinear(b);
  return L > 0.179 ? '#000' : '#fff';
}

/**
 * Maps CSS named colors (as returned by the workflow service color metadata)
 * to their hex equivalents that fit the dark dashboard palette.
 * Only named strings need mapping; '#rrggbb' values pass through unchanged.
 */
const NAMED_TO_HEX = {
  yellow:  '#e7b30e',
  amber:   '#e7b500',
  blue:    '#4d4dbb',
  green:   '#22a362',
  lime:    '#65a30d',
  red:     '#c0392b',
  orange:  '#8c5700',
  purple:  '#8c4dbb',
  magenta: '#c0287a',
  pink:    '#8c4d6c',
  gray:    '#6b7280',
  grey:    '#6b7280',
  white:   '#d0d0d0',
  black:   '#444444',
  cyan:    '#0891b2',
  teal:    '#0f766e',
};

/**
 * Normalizes a color value to a hex string.
 * Named color strings (e.g. 'yellow') are mapped to their hex equivalents.
 * Hex strings (e.g. '#e7b30e') pass through unchanged.
 * @param {string} color
 * @returns {string} hex color string starting with '#'
 */
function normalizeToHex(color) {
  if (!color) return '#666666';
  const c = color.trim();
  if (c.startsWith('#')) return c;
  return NAMED_TO_HEX[c.toLowerCase()] || '#666666';
}

/**
 * Returns true if the status is a terminal/completed state
 * (excluded from stale entity detection).
 * @param {string} status
 * @returns {boolean}
 */
const TERMINAL_STATUSES = new Set([
  'done', 'cancelled', 'closed', 'wont_fix',
  'verified', 'rejected', 'promoted', 'approved', 'completed',
]);

function isTerminalStatus(status) {
  return TERMINAL_STATUSES.has(status);
}

const CANCELLED_STATUSES = new Set([
  'cancelled', 'closed', 'wont_fix', 'rejected',
]);

function isCancelledStatus(status) {
  return CANCELLED_STATUSES.has((status || '').toLowerCase());
}

// Per-entity-type map of statuses that should be hidden when "Show all items" is OFF.
// Falls back to TERMINAL_STATUSES ∪ CANCELLED_STATUSES for unknown entity types.
// See REQ-F-005 (T-E27-F10-005).
const HIDDEN_TERMINAL_BY_TYPE = {
  epic:        new Set(['completed', 'cancelled', 'closed', 'wont_fix', 'rejected']),
  feature:     new Set(['completed', 'cancelled', 'closed', 'wont_fix', 'rejected']),
  task:        new Set(['completed', 'done', 'cancelled', 'closed', 'wont_fix', 'rejected']),
  question:    new Set(['resolved', 'withdrawn', 'superseded', 'archived']),
  bug:         new Set(['completed', 'done', 'verified', 'closed', 'wont_fix', 'rejected']),
  change_card: new Set(['completed', 'done', 'approved', 'rejected', 'closed']),
  tech_debt:   new Set(['completed', 'done', 'resolved', 'cancelled', 'closed', 'wont_fix', 'rejected', 'archived']),
  idea:        new Set(['converted', 'archived']),
};

/**
 * Returns true if the given status should be hidden from the tree when the
 * "Show all items" checkbox is OFF, for the given entity type.
 * Falls back to the union of TERMINAL_STATUSES and CANCELLED_STATUSES if
 * entityType is unknown — defensive default that hides terminal items rather than leaking them.
 *
 * @param {string} status      e.g. 'completed', 'converted', 'cancelled'
 * @param {string} entityType  one of 'epic'|'feature'|'task'|'bug'|'change_card'|'tech_debt'|'idea'
 * @returns {boolean}
 */
function isHiddenTerminalStatus(status, entityType) {
  const s = (status || '').toLowerCase();
  const set = HIDDEN_TERMINAL_BY_TYPE[entityType];
  if (set) return set.has(s);
  return TERMINAL_STATUSES.has(s) || CANCELLED_STATUSES.has(s);
}

/** Prefix for synthetic folder keys used when a clicked directory has no associated entity. */
const FOLDER_KEY_PREFIX = 'folder:';

/**
 * Formats an ISO date string (YYYY-MM-DD or ISO 8601 with time) as a short
 * human-readable date, e.g. "May 8" or "May 8, 2025" if cross-year.
 * Parses the date part directly from the ISO string (no Date object) to avoid
 * local-timezone day-shift on midnight-UTC timestamps.
 * @param {string} isoString
 * @returns {string} e.g. "May 8" or "May 8, 2025" or "—" when absent
 */
function formatDateOnly(isoString) {
  if (!isoString) return '—';
  // Handle sql.NullTime object { Time: "...", Valid: bool }
  if (typeof isoString === 'object' && isoString !== null) {
    if (!isoString.Valid) return '—';
    isoString = isoString.Time;
  }
  if (!isoString) return '—';
  try {
    // Parse date part directly from ISO string to avoid timezone day-shift.
    // e.g. "2026-05-08T00:00:00Z" → "2026-05-08"
    const datePart = String(isoString).split('T')[0];
    const [yearStr, monStr, dayStr] = datePart.split('-');
    const year = parseInt(yearStr, 10);
    const mon  = parseInt(monStr, 10) - 1; // 0-based
    const day  = parseInt(dayStr, 10);
    if (isNaN(year) || isNaN(mon) || isNaN(day) || year < 2) return '—';
    const months = ['Jan','Feb','Mar','Apr','May','Jun',
                    'Jul','Aug','Sep','Oct','Nov','Dec'];
    const monLabel = months[mon];
    const nowYear = new Date().getFullYear();
    if (year !== nowYear) {
      return `${monLabel} ${day}, ${year}`;
    }
    return `${monLabel} ${day}`;
  } catch {
    return '—';
  }
}

/**
 * Formats an ISO timestamp to a short human-readable date.
 * e.g. "Apr 9" or "Apr 9, 2024" if year differs from current.
 * @param {string} isoString
 * @returns {string}
 */
function formatDate(isoString) {
  if (!isoString) return '';
  // sql.NullTime serializes as {Time: "...", Valid: bool}
  if (typeof isoString === 'object' && isoString !== null) {
    if (!isoString.Valid) return '';
    isoString = isoString.Time;
  }
  if (!isoString) return '';
  try {
    const d = new Date(isoString);
    if (isNaN(d.getTime()) || d.getFullYear() < 2) return '';
    const now = new Date();
    const months = ['Jan','Feb','Mar','Apr','May','Jun',
                    'Jul','Aug','Sep','Oct','Nov','Dec'];
    const mon = months[d.getMonth()];
    const day = d.getDate();
    const hh  = String(d.getHours()).padStart(2, '0');
    const mm  = String(d.getMinutes()).padStart(2, '0');
    const ss  = String(d.getSeconds()).padStart(2, '0');
    const time = `${hh}:${mm}:${ss}`;
    if (d.getFullYear() !== now.getFullYear()) {
      return `${mon} ${day}, ${d.getFullYear()} ${time}`;
    }
    return `${mon} ${day} ${time}`;
  } catch {
    return '';
  }
}

/**
 * Formats an ISO timestamp to a short human-readable date+time.
 * e.g. "Apr 9 14:32" or "Apr 9, 2024 14:32" if year differs.
 * @param {string} isoString
 * @returns {string}
 */
function formatDateTime(isoString) {
  if (!isoString) return '';
  // sql.NullTime serializes as {Time: "...", Valid: bool}
  if (typeof isoString === 'object' && isoString !== null) {
    if (!isoString.Valid) return '';
    isoString = isoString.Time;
  }
  if (!isoString) return '';
  try {
    const d = new Date(isoString);
    if (isNaN(d.getTime()) || d.getFullYear() < 2) return '';
    const now = new Date();
    const months = ['Jan','Feb','Mar','Apr','May','Jun',
                    'Jul','Aug','Sep','Oct','Nov','Dec'];
    const mon = months[d.getMonth()];
    const day = d.getDate();
    const hh  = String(d.getHours()).padStart(2, '0');
    const mm  = String(d.getMinutes()).padStart(2, '0');
    const ss  = String(d.getSeconds()).padStart(2, '0');
    const time = `${hh}:${mm}:${ss}`;
    if (d.getFullYear() !== now.getFullYear()) {
      return `${mon} ${day}, ${d.getFullYear()} ${time}`;
    }
    return `${mon} ${day} ${time}`;
  } catch {
    return isoString;
  }
}

/**
 * Formats a duration in milliseconds as hh:mm:ss.
 * @param {number} ms
 * @returns {string}
 */
function formatDuration(ms) {
  const totalSec = Math.floor(ms / 1000);
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  return `${String(h).padStart(2,'0')}:${String(m).padStart(2,'0')}:${String(s).padStart(2,'0')}`;
}

/**
 * Returns the number of whole days since an ISO timestamp.
 * @param {string} isoString
 * @returns {number}
 */
function daysSince(isoString) {
  if (!isoString) return 0;
  try {
    const d = new Date(isoString);
    const now = new Date();
    const ms = now.getTime() - d.getTime();
    return Math.floor(ms / (1000 * 60 * 60 * 24));
  } catch {
    return 0;
  }
}

/**
 * Creates a status badge element.
 * @param {string} status
 * @param {boolean} [small=false]
 * @returns {HTMLElement}
 */
function makeStatusBadge(status, small = false) {
  const el = document.createElement('span');
  el.className = 'status-badge' + (small ? ' status-badge-sm' : '');
  el.style.background = getStatusColor(status);
  el.textContent = status.replace(/_/g, ' ');
  return el;
}

/**
 * Creates a status dot element.
 * @param {string} status
 * @returns {HTMLElement}
 */
function makeStatusDot(status) {
  const el = document.createElement('span');
  el.className = 'status-dot';
  el.style.background = getStatusColor(status);
  el.title = status;
  return el;
}


/**
 * Escapes HTML special characters to prevent XSS in dynamic content.
 * @param {string} str
 * @returns {string}
 */
function escapeHtml(str) {
  if (!str) return '';
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}


const TAB_DISPLAY_NAMES = {
  overview:    'Overview',
  dashboard:   'Dashboard',
  info:        'Spec',
  transitions: 'History',
  files:       'Files',
};


/**
 * Renders a markdown string into paneEl and appends an Edit button toolbar.
 * Used by the initial load AND after a successful save (to re-render updated content).
 * @param {string} rawContent - raw markdown string to render
 * @param {HTMLElement} paneEl - container element to update
 */
function parseFrontmatter(rawContent) {
  // Task files have a leading newline before ---; strip leading whitespace first.
  const trimmed = rawContent.replace(/^\s*/, '');
  if (!trimmed.startsWith('---')) return { frontmatter: null, body: rawContent };
  const end = trimmed.indexOf('\n---', 3);
  if (end === -1) return { frontmatter: null, body: rawContent };
  const yamlBlock = trimmed.slice(4, end);
  const body = trimmed.slice(end + 4).replace(/^\n/, '');

  const entries = [];
  let currentKey = null;
  let listItems = [];
  let scalarVal = '';

  function flush() {
    if (!currentKey) return;
    entries.push([currentKey, listItems.length > 0 ? listItems : scalarVal]);
    currentKey = null; listItems = []; scalarVal = '';
  }

  for (const line of yamlBlock.split('\n')) {
    const stripped = line.trim();
    if (stripped === '') continue;
    if (stripped.startsWith('- ')) {
      if (currentKey) listItems.push(stripped.slice(2));
    } else {
      flush();
      const colon = stripped.indexOf(':');
      if (colon === -1) continue;
      currentKey = stripped.slice(0, colon).trim();
      scalarVal = stripped.slice(colon + 1).trim();
    }
  }
  flush();

  return { frontmatter: entries.length ? entries : null, body };
}

function renderFrontmatterTable(entries) {
  const rows = entries.map(([k, v]) => {
    let displayVal;
    if (Array.isArray(v)) {
      displayVal = v.length === 0
        ? '<em style="opacity:0.4">—</em>'
        : `<ul style="margin:0;padding-left:14px">${v.map(i => `<li>${escapeHtml(i)}</li>`).join('')}</ul>`;
    } else {
      displayVal = v === '' ? '<em style="opacity:0.4">—</em>' : escapeHtml(v);
    }
    return `<tr><td style="white-space:nowrap;font-weight:500;color:var(--fg-dim);vertical-align:top;padding-right:12px">${escapeHtml(k)}</td><td>${displayVal}</td></tr>`;
  }).join('');
  return `<details class="frontmatter-block" open>
    <summary style="cursor:pointer;font-size:11px;color:var(--fg-dim);margin-bottom:6px;user-select:none">Frontmatter</summary>
    <table style="font-size:11px;margin-bottom:16px;width:100%;border-collapse:collapse">
      <tbody>${rows}</tbody>
    </table>
  </details>`;
}

export { CANCELLED_STATUSES, FOLDER_KEY_PREFIX, HIDDEN_TERMINAL_BY_TYPE, NAMED_TO_HEX, STATUS_COLORS, TAB_DISPLAY_NAMES, TERMINAL_STATUSES, daysSince, escapeHtml, formatDate, formatDateOnly, formatDateTime, formatDuration, getContrastColor, getStatusColor, isCancelledStatus, isHiddenTerminalStatus, isTerminalStatus, makeStatusBadge, makeStatusDot, normalizeToHex, parseFrontmatter, renderFrontmatterTable };
