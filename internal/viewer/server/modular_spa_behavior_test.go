package server_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	viewerassets "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

const behaviorDriverJS = `
const elements = new Map();
let metaToken = 'a'.repeat(64);

function makeEl(id) {
  let html = '';
  let cachedRows = null;
  const el = {
    id,
    className: '',
    style: {},
    dataset: {},
    classList: { contains: () => false, add() {}, remove() {}, toggle() {} },
    get innerHTML() { return html; },
    set innerHTML(v) { html = String(v); cachedRows = null; },
    textContent: '',
    value: '',
    checked: false,
    onclick: null,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    appendChild() {},
    remove() {},
    getAttribute() { return null; },
    setAttribute() {},
    querySelector() { return null; },
    querySelectorAll(sel) {
      if (sel !== '[data-sprint-item-key]') return [];
      if (cachedRows) return cachedRows;
      const out = [];
      const re = /data-sprint-item-key="([^"]+)"/g;
      let m;
      while ((m = re.exec(html)) !== null) {
        const key = m[1];
        const handlers = {};
        out.push({
          getAttribute: (a) => (a === 'data-sprint-item-key' ? key : null),
          addEventListener: (ev, fn) => { handlers[ev] = fn; },
          _fire: (ev, payload) => { if (handlers[ev]) handlers[ev](payload || { preventDefault() {} }); },
        });
      }
      cachedRows = out;
      return out;
    },
  };
  return el;
}

function getEl(id) {
  if (!elements.has(id)) elements.set(id, makeEl(id));
  return elements.get(id);
}

function defGlobal(name, value) {
  Object.defineProperty(globalThis, name, { value, configurable: true, writable: true, enumerable: true });
}
defGlobal('window', globalThis);
defGlobal('location', { href: 'http://127.0.0.1:8080/', origin: 'http://127.0.0.1:8080', search: '' });
defGlobal('history', { pushState() {}, replaceState() {} });
defGlobal('localStorage', { getItem: () => null, setItem() {} });
defGlobal('navigator', {});
defGlobal('document', {
  readyState: 'loading',
  body: makeEl('body'),
  addEventListener() {},
  getElementById: (id) => getEl(id),
  createElement: (tag) => makeEl(tag),
  querySelector: (sel) => {
    if (sel === 'meta[name="shark-csrf-token"]' && metaToken !== null) {
      return { getAttribute: (a) => (a === 'content' ? metaToken : null) };
    }
    return null;
  },
  querySelectorAll: () => [],
});

function assert(cond, msg) {
  if (!cond) throw new Error('ASSERT FAIL: ' + msg);
}

await import('./app.js');
const { state } = await import('./state.js');
const { renderSprintHealthColumns, renderSprintOverview } = await import('./sprint-overview.js');
const { renderSprintItemRow, renderSprintPlan } = await import('./sprint-plan-report.js');
const { renderSprintModePanels } = await import('./sprint-mode.js');
const { renderSidebar } = await import('./sidebar.js');
const { mutationHeaders } = await import('./api-mutations.js');
const { loadProjectData } = await import('./loader.js');
const { loadNotesInto, weightedProgress } = await import('./overview-data.js');
const { mutationTargetsForEntity } = await import('./entity-mutation-forms.js');
const { STATUS_COLORS } = await import('./utils.js');

// 1. All 4 data-sprint-item-key emitters (and 0 inline onclick=).
state.recentActivity = [{ entity_key: 'T-CHG-1', to_status: 'active' }];
const blockedPayload = {
  sprint: { key: 'S001', name: 'S1' },
  backlog: {
    groups: [
      { status_category: 'blocked', items: [{ key: 'T-BLK-1', title: 'Blocked' }, { key: 'T-CHG-1', title: 'Changed' }] },
    ],
  },
};
const healthHtml = renderSprintHealthColumns(blockedPayload);
assert(healthHtml.includes('data-sprint-item-key="T-BLK-1"'), 'renderSprintHealthColumns missing data-sprint-item-key');
assert(!healthHtml.includes('onclick='), 'renderSprintHealthColumns must not emit inline onclick=');

const overviewHtml = renderSprintOverview(blockedPayload);
const recentHdr = '<div class="ov-section-header">Recent Changes</div>';
const recentStart = overviewHtml.indexOf(recentHdr);
assert(recentStart >= 0, 'renderSprintOverview missing Recent Changes section');
const recentEnd = overviewHtml.indexOf('</section>', recentStart);
assert(recentEnd > recentStart, 'renderSprintOverview Recent Changes section unclosed');
const recentSection = overviewHtml.slice(recentStart, recentEnd);
assert(recentSection.includes('data-sprint-item-key="T-CHG-1"'), 'Recent Changes missing data-sprint-item-key');

const rowHtml = renderSprintItemRow({ key: 'T-ROW-1', title: 'Row' }, null);
assert(rowHtml.includes('data-sprint-item-key="T-ROW-1"'), 'renderSprintItemRow missing data-sprint-item-key');

const planHtml = renderSprintPlan(
  { sprint: { key: 'S001' }, candidate_items: [] },
  {},
  { backlog: { groups: [{ status_category: 'active', items: [{ key: 'T-PLN-1', title: 'Plan', status: 'draft' }] }] } },
);
assert(planHtml.includes('data-sprint-item-key="T-PLN-1"'), 'renderSprintPlan missing data-sprint-item-key');

// 2. sprint-mode.js delegated click, Enter, and Space routing to selectSprintItem.
state.appState = 'sprint';
state.sprintViewTab = 'overview';
state.sprintSelectedKey = null;
state.sprintOverviewData = {
  sprint: { key: 'S001', name: 'S1' },
  backlog: {
    groups: [
      {
        status_category: 'blocked',
        items: [
          { key: 'T-CLICK-1', title: 'Click' },
          { key: 'T-ENTER-1', title: 'Enter' },
          { key: 'T-SPACE-1', title: 'Space' },
        ],
      },
    ],
  },
};
const mainPanel = getEl('sprint-main-panel');
renderSprintModePanels();
const rows = mainPanel.querySelectorAll('[data-sprint-item-key]');
assert(rows.length >= 3, 'expected at least 3 delegated rows, got ' + rows.length);

const clickRow = rows.find(r => r.getAttribute('data-sprint-item-key') === 'T-CLICK-1');
const enterRow = rows.find(r => r.getAttribute('data-sprint-item-key') === 'T-ENTER-1');
const spaceRow = rows.find(r => r.getAttribute('data-sprint-item-key') === 'T-SPACE-1');
assert(clickRow && enterRow && spaceRow, 'missing expected delegated sprint rows');

clickRow._fire('click');
assert(state.sprintSelectedKey === 'T-CLICK-1', 'click did not select T-CLICK-1: ' + state.sprintSelectedKey);

let enterPrevented = false;
enterRow._fire('keydown', { key: 'Enter', preventDefault() { enterPrevented = true; } });
assert(state.sprintSelectedKey === 'T-ENTER-1', 'Enter did not select T-ENTER-1: ' + state.sprintSelectedKey);
assert(enterPrevented, 'Enter did not call preventDefault');

let tabPrevented = false;
spaceRow._fire('keydown', { key: 'Tab', preventDefault() { tabPrevented = true; } });
assert(state.sprintSelectedKey === 'T-ENTER-1', 'Tab must not select T-SPACE-1: ' + state.sprintSelectedKey);
assert(!tabPrevented, 'Tab must not call preventDefault');

let spacePrevented = false;
spaceRow._fire('keydown', { key: ' ', preventDefault() { spacePrevented = true; } });
assert(state.sprintSelectedKey === 'T-SPACE-1', 'Space did not select T-SPACE-1: ' + state.sprintSelectedKey);
assert(spacePrevented, 'Space did not call preventDefault');

// 3. sidebar.js delegated [data-sprint-item-key] click routing.
state.treeData = [];
state.hierarchyData = { epics: [] };
renderSidebar();
const sidebarContent = getEl('sidebar-content');
assert(typeof sidebarContent.onclick === 'function', 'sidebarContent.onclick not bound');
sidebarContent.onclick({
  target: {
    closest: (sel) => sel === '[data-sprint-item-key]'
      ? { getAttribute: (a) => (a === 'data-sprint-item-key' ? 'T-SIDE-1' : null) }
      : null,
  },
});
assert(state.sprintSelectedKey === 'T-SIDE-1', 'sidebar click did not select T-SIDE-1: ' + state.sprintSelectedKey);

// 4. mutationHeaders CSRF token attachment & absence handling (T15).
const hdrs = mutationHeaders(true);
assert(hdrs['X-Shark-Token'] === 'a'.repeat(64), 'mutationHeaders missing X-Shark-Token');
assert(hdrs['Content-Type'] === 'application/json', 'mutationHeaders missing Content-Type');
metaToken = null;
const noTokHdrs = mutationHeaders(true);
assert(!('X-Shark-Token' in noTokHdrs), 'mutationHeaders must omit X-Shark-Token when meta missing');

// 5. loader.js workflowMeta.levels population (F2/H2), color normalization, and transition targets.
const workflowMetaPayload = {
  levels: {
    task: {
      level: 'task',
      statuses: [
        { name: 'custom_review', color: 'cyan', progress_weight: 0.2 },
        { name: 'done_custom', color: '#22a362', progress_weight: 1.0 },
      ],
      transitions: [{ from: 'draft', to: 'development', direction: 'forward' }],
    },
  },
};
const evilNote = "it's a trap'><meta http-equiv=refresh content=0;url=http://127.0.0.1:9/evil>";
defGlobal('fetch', async (url) => {
  const s = String(url);
  if (s.includes('/workflow-meta')) return { ok: true, json: async () => workflowMetaPayload };
  if (s.includes('/tags')) return { ok: true, json: async () => ({ tags: [] }) };
  if (s.includes('/hierarchy')) return { ok: true, json: async () => ({ epics: [] }) };
  if (s.includes('/nav-folders')) return { ok: true, json: async () => ({ folders: [] }) };
  if (s.includes('/notes/')) {
    const notes = [1, 2, 3, 4, 5].map(i => ({ note_type: 'comment', content: 'n' + i }));
    notes.push({ note_type: 'comment', content: evilNote });
    return { ok: true, json: async () => ({ notes }) };
  }
  return { ok: true, json: async () => ({}) };
});
await loadProjectData();
assert(Boolean(state.workflowMeta && state.workflowMeta.levels && state.workflowMeta.levels.task), 'loader did not populate state.workflowMeta.levels');
assert(STATUS_COLORS.custom_review === '#0891b2', 'loader did not normalize named color cyan to #0891b2: ' + STATUS_COLORS.custom_review);
const targets = mutationTargetsForEntity({ type: 'task', status: 'draft' });
assert(Array.isArray(targets) && targets.length === 1 && targets[0] === 'development', 'mutationTargetsForEntity missing development: ' + JSON.stringify(targets));

// 6. weightedProgress scales 0-1 weights to 0-100 percent (M1).
assert(weightedProgress({ done_custom: 1 }, 1) === 100, 'weightedProgress must return 100 for weight 1.0');
assert(weightedProgress({ custom_review: 1 }, 1) === 20, 'weightedProgress must return 20 for weight 0.2');

// 7. loadNotesInto escapes apostrophe and HTML injection in data-notes-remaining (F1/T9).
const notesEl = makeEl('notes-probe');
await loadNotesInto(notesEl, 'T-E01-F01-001');
assert(!notesEl.innerHTML.includes('<meta '), 'loadNotesInto left unescaped <meta tag in attribute');
const remMatch = notesEl.innerHTML.match(/data-notes-remaining="([^"]*)"/);
assert(remMatch && remMatch[1], 'loadNotesInto missing double-quoted data-notes-remaining');
const unescaped = remMatch[1]
  .replace(/&quot;/g, '"')
  .replace(/&#39;/g, "'")
  .replace(/&lt;/g, '<')
  .replace(/&gt;/g, '>')
  .replace(/&amp;/g, '&');
const parsedNotes = JSON.parse(unescaped);
assert(Array.isArray(parsedNotes) && parsedNotes.length === 1 && parsedNotes[0].content === evilNote, 'loadNotesInto escaped JSON did not round-trip');
`

func runModularSPABehaviorProbe(t *testing.T, servedJS map[string][]byte) error {
	t.Helper()
	nodePath, err := exec.LookPath("node")
	require.NoError(t, err, "node is required for I-01 behavioral SPA probe")
	dir := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`+"\n"), 0o600); writeErr != nil {
		return fmt.Errorf("write probe package.json: %w", writeErr)
	}
	for name, data := range servedJS {
		if writeErr := os.WriteFile(filepath.Join(dir, name), data, 0o600); writeErr != nil {
			return fmt.Errorf("write probe module %s: %w", name, writeErr)
		}
	}
	driverPath := filepath.Join(dir, "driver.mjs")
	if writeErr := os.WriteFile(driverPath, []byte(behaviorDriverJS), 0o600); writeErr != nil {
		return fmt.Errorf("write probe driver.mjs: %w", writeErr)
	}
	cmd := exec.CommandContext(t.Context(), nodePath, driverPath)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		return fmt.Errorf("behavior probe failed: %w\n%s", runErr, string(out))
	}
	return nil
}

func loadEmbeddedJSMap(t *testing.T) map[string][]byte {
	t.Helper()
	entries, err := fs.ReadDir(viewerassets.JSFS, "assets/js")
	require.NoError(t, err)
	out := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		data, readErr := fs.ReadFile(viewerassets.JSFS, "assets/js/"+entry.Name())
		require.NoError(t, readErr)
		out[entry.Name()] = data
	}
	return out
}

var behaviorProbeMutants = []struct {
	name    string
	file    string
	old     string
	new     string
	wantErr string
}{
	{
		name:    "sprint-mode click handler no-op",
		file:    "sprint-mode.js",
		old:     "el.addEventListener('click', () => selectSprintItem(key));",
		new:     "el.addEventListener('click', () => void key);",
		wantErr: "ASSERT FAIL: click did not select T-CLICK-1",
	},
	{
		name:    "sprint-mode keydown handler no-op",
		file:    "sprint-mode.js",
		old:     "        selectSprintItem(key);",
		new:     "        void key;",
		wantErr: "ASSERT FAIL: Enter did not select T-ENTER-1",
	},
	{
		name:    "sprint-mode keydown accepts all keys",
		file:    "sprint-mode.js",
		old:     "if (ev.key === 'Enter' || ev.key === ' ') {",
		new:     "if (true) {",
		wantErr: "ASSERT FAIL: Tab must not select T-SPACE-1",
	},
	{
		name:    "sprint-mode keydown drops preventDefault",
		file:    "sprint-mode.js",
		old:     "        ev.preventDefault();",
		new:     "        void ev;",
		wantErr: "ASSERT FAIL: Enter did not call preventDefault",
	},
	{
		name:    "sprint-overview blocker row drops data-sprint-item-key",
		file:    "sprint-overview.js",
		old:     "data-sprint-item-key=\"${key}\">\n          <span class=\"sprint-item-key\">${key}</span>",
		new:     "data-removed-key=\"${key}\">\n          <span class=\"sprint-item-key\">${key}</span>",
		wantErr: "ASSERT FAIL: renderSprintHealthColumns missing data-sprint-item-key",
	},
	{
		name:    "sprint-overview recent changes drops data-sprint-item-key",
		file:    "sprint-overview.js",
		old:     "data-sprint-item-key=\"${key}\">\n          <span class=\"sprint-item-key\">${escapeHtml(ts)}</span>",
		new:     "data-removed-key=\"${key}\">\n          <span class=\"sprint-item-key\">${escapeHtml(ts)}</span>",
		wantErr: "ASSERT FAIL: Recent Changes missing data-sprint-item-key",
	},
	{
		name:    "sprint-plan-report assigned row drops data-sprint-item-key",
		file:    "sprint-plan-report.js",
		old:     `class="sprint-plan-assigned-row" role="button" tabindex="0" data-sprint-item-key="${key}"`,
		new:     `class="sprint-plan-assigned-row" role="button" tabindex="0" data-removed-key="${key}"`,
		wantErr: "ASSERT FAIL: renderSprintPlan missing data-sprint-item-key",
	},
	{
		name:    "sprint-plan-report item row drops data-sprint-item-key",
		file:    "sprint-plan-report.js",
		old:     `class="sprint-item-row${selectedClass}" role="button" tabindex="0" data-sprint-item-key="${key}"`,
		new:     `class="sprint-item-row${selectedClass}" role="button" tabindex="0" data-removed-key="${key}"`,
		wantErr: "ASSERT FAIL: renderSprintItemRow missing data-sprint-item-key",
	},
	{
		name:    "api-mutations drops X-Shark-Token",
		file:    "api-mutations.js",
		old:     "headers['X-Shark-Token'] = token;",
		new:     "void token;",
		wantErr: "ASSERT FAIL: mutationHeaders missing X-Shark-Token",
	},
	{
		name:    "loader checks meta.statuses instead of meta.levels",
		file:    "loader.js",
		old:     "if (meta && meta.levels && typeof meta.levels === 'object') {",
		new:     "if (meta && meta.statuses) {",
		wantErr: "ASSERT FAIL: loader did not populate state.workflowMeta.levels",
	},
	{
		name:    "overview-data drops weightedProgress 100x scale",
		file:    "overview-data.js",
		old:     "return Math.round((acc / total) * 100);",
		new:     "return Math.round(acc / total);",
		wantErr: "ASSERT FAIL: weightedProgress must return 100 for weight 1.0",
	},
	{
		name:    "overview-data leaves data-notes-remaining unescaped",
		file:    "overview-data.js",
		old:     `data-notes-remaining="${escapeHtml(JSON.stringify(remaining))}"`,
		new:     `data-notes-remaining='${JSON.stringify(remaining)}'`,
		wantErr: "ASSERT FAIL: loadNotesInto left unescaped <meta tag in attribute",
	},
}

func TestModularSPA_I01_BehaviorProbeKillsMutants(t *testing.T) {
	base := loadEmbeddedJSMap(t)
	require.NoError(t, runModularSPABehaviorProbe(t, base))

	for _, tc := range behaviorProbeMutants {
		t.Run(tc.name, func(t *testing.T) {
			cloned := make(map[string][]byte, len(base))
			for k, v := range base {
				cloned[k] = v
			}
			orig := cloned[tc.file]
			require.True(t, bytes.Contains(orig, []byte(tc.old)), "mutant target missing in %s", tc.file)
			cloned[tc.file] = bytes.Replace(orig, []byte(tc.old), []byte(tc.new), 1)
			require.ErrorContains(t, runModularSPABehaviorProbe(t, cloned), tc.wantErr, "mutant %q did not fail with expected assertion", tc.name)
		})
	}
}
