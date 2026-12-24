package server_test

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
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

globalThis.window = globalThis;
globalThis.location = { href: 'http://127.0.0.1:8080/', search: '' };
globalThis.history = { pushState() {}, replaceState() {} };
globalThis.localStorage = { getItem: () => null, setItem() {} };
globalThis.navigator = {};
globalThis.document = {
  readyState: 'loading',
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
};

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
assert(overviewHtml.includes('data-sprint-item-key="T-CHG-1"'), 'renderSprintOverview missing data-sprint-item-key');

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

enterRow._fire('keydown', { key: 'Enter', preventDefault() {} });
assert(state.sprintSelectedKey === 'T-ENTER-1', 'Enter did not select T-ENTER-1: ' + state.sprintSelectedKey);

spaceRow._fire('keydown', { key: ' ', preventDefault() {} });
assert(state.sprintSelectedKey === 'T-SPACE-1', 'Space did not select T-SPACE-1: ' + state.sprintSelectedKey);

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
`

func runModularSPABehaviorProbe(t *testing.T, servedJS map[string][]byte) error {
	t.Helper()
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping behavioral SPA probe")
	}
	dir := t.TempDir()
	for name, data := range servedJS {
		if writeErr := os.WriteFile(filepath.Join(dir, name), data, 0o600); writeErr != nil {
			return writeErr
		}
	}
	driverPath := filepath.Join(dir, "driver.mjs")
	if writeErr := os.WriteFile(driverPath, []byte(behaviorDriverJS), 0o600); writeErr != nil {
		return writeErr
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
	name string
	file string
	old  string
	new  string
}{
	{name: "sprint-mode click handler no-op", file: "sprint-mode.js", old: "el.addEventListener('click', () => selectSprintItem(key));", new: "el.addEventListener('click', () => void key);"},
	{name: "sprint-mode keydown handler no-op", file: "sprint-mode.js", old: "        selectSprintItem(key);", new: "        void key;"},
	{name: "sprint-overview drops data-sprint-item-key", file: "sprint-overview.js", old: "data-sprint-item-key", new: "data-removed-key"},
	{name: "sprint-plan-report drops data-sprint-item-key", file: "sprint-plan-report.js", old: "data-sprint-item-key", new: "data-removed-key"},
	{name: "api-mutations drops X-Shark-Token", file: "api-mutations.js", old: "headers['X-Shark-Token'] = token;", new: "void token;"},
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
			cloned[tc.file] = bytes.ReplaceAll(orig, []byte(tc.old), []byte(tc.new))
			assert.Error(t, runModularSPABehaviorProbe(t, cloned), "mutant %q survived behavioral probe", tc.name)
		})
	}
}
