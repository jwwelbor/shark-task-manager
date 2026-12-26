'use strict';

const fs = require('node:fs');
const http = require('node:http');
const net = require('node:net');
const os = require('node:os');
const path = require('node:path');
const { spawn, execFileSync } = require('node:child_process');

const EVIL_NOTE = "it's fine'><meta http-equiv=refresh content=0;url=http://127.0.0.1:9/evil>";
const ADVERSARIAL_SPEC_MD = [
  '# Adversarial Spec',
  '',
  "<script>window.__xss='script'</script>",
  `<img src="data:image/gif;base64,INVALID" onerror="window.__xss='img'">`,
  `<svg onload="window.__xss='svg'"></svg>`,
  '',
  "[evil](javascript:window.__xss='href')",
  '',
  '<div><style>body{display:none!important}</style></div>',
  '<div id="overlay-probe" style="position:fixed;inset:0;z-index:99999;background:red">overlay</div>',
  '',
  '```mermaid',
  'flowchart LR',
  '  A[Start] --> B[End]',
  '```',
  '',
  '```mermaid',
  'flowchart LR',
  `  C["<img src=x onerror=window.__xss='mermaid'>"] --> D[Safe]`,
  `  click D "javascript:window.__xss='click'"`,
  '```',
  '',
  '```mermaid',
  'sequenceDiagram',
  '  A->>B: hello',
  '  Note over A,B: note',
  '```',
  '',
  '```mermaid',
  'flowchart LR',
  '  subgraph G[Group]',
  '    E --> F',
  '  end',
  '```',
  '',
  '```mermaid',
  'gitGraph',
  '  commit',
  '  branch dev',
  '  commit',
  '```',
  '',
  '```mermaid',
  'classDiagram',
  '  Shape <|-- Circle',
  '```',
  '',
  '```mermaid',
  'erDiagram',
  '  CUSTOMER ||--o{ ORDER : places',
  '```',
  '',
  '```mermaid',
  '%%{init: {"theme": "default"}}%%',
  'gitGraph',
  '  commit',
  '  branch light',
  '  commit',
  '```',
  '',
  '```mermaid',
  '%%{init: {"theme": "forest", "themeVariables": {"primaryTextColor": "#000000"}}}%%',
  'sequenceDiagram',
  '  A->>B: hello',
  '```',
  '',
  '```mermaid',
  'requirementDiagram',
  '  requirement login {',
  '    id: 1',
  '  }',
  '```',
  '',
  '```mermaid',
  'json',
  '{"a": 1}',
  '```',
  '',
].join('\n');

function cleanEnv(extra = {}) {
  const env = { ...process.env };
  for (const k of [
    'SHARK_DB_BACKEND', 'SHARK_DB_URL', 'SHARK_AUTH_TOKEN', 'SHARK_AUTH_TOKEN_FILE',
    'TURSO_DATABASE_URL', 'TURSO_AUTH_TOKEN', 'LIBSQL_URL', 'LIBSQL_AUTH_TOKEN',
  ]) {
    delete env[k];
  }
  return { ...env, ...extra };
}

function resolveBinaries() {
  let sharkBin = process.env.SHARK_E2E_SHARK_BIN;
  let serverBin = process.env.SHARK_E2E_SERVER_BIN;
  let ownedDir = null;
  if (!sharkBin || !serverBin) {
    ownedDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shark-e2e-bins-'));
    const repoRoot = path.resolve(__dirname, '../..');
    sharkBin = path.join(ownedDir, 'shark');
    serverBin = path.join(ownedDir, 'server');
    try {
      execFileSync('go', ['build', '-o', sharkBin, './cmd/shark/main.go'], { cwd: repoRoot, env: cleanEnv(), stdio: 'pipe' });
      execFileSync('go', ['build', '-o', serverBin, './cmd/server'], { cwd: repoRoot, env: cleanEnv(), stdio: 'pipe' });
    } catch (err) {
      fs.rmSync(ownedDir, { recursive: true, force: true });
      throw err;
    }
  }
  return { sharkBin, serverBin, ownedDir };
}

function findFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      srv.close(() => resolve(addr.port));
    });
  });
}

function waitForHealth(url, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  return new Promise((resolve, reject) => {
    const attempt = () => {
      const req = http.get(`${url}/health`, (res) => {
        res.resume();
        if (res.statusCode === 200) return resolve();
        if (Date.now() > deadline) return reject(new Error(`health returned ${res.statusCode}`));
        setTimeout(attempt, 100);
      });
      req.on('error', (err) => {
        if (Date.now() > deadline) return reject(err);
        setTimeout(attempt, 100);
      });
    };
    attempt();
  });
}

function runShark(sharkBin, root, dbPath, args) {
  try {
    return execFileSync(sharkBin, [...args, '--db', dbPath], {
      cwd: root,
      env: cleanEnv({ SHARK_DB_BACKEND: 'sqlite', SHARK_DB_URL: dbPath }),
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  } catch (err) {
    throw new Error(`shark ${args.join(' ')} failed: ${err.stderr || err.stdout || err.message}`);
  }
}

function writeFileEnsure(filePath, content) {
  fs.mkdirSync(path.dirname(filePath), { recursive: true });
  fs.writeFileSync(filePath, content, 'utf8');
}

function seedProject(sharkBin, parentDir) {
  const root = path.join(parentDir, 'project');
  fs.mkdirSync(root, { recursive: true });
  const dbPath = path.join(root, 'shark-tasks.db');

  writeFileEnsure(path.join(root, '.sharkconfig.json'), JSON.stringify({
    database: { backend: 'sqlite', url: dbPath, skip_migrations: false },
  }, null, 2) + '\n');
  writeFileEnsure(path.join(root, '.env'), 'SECRET=do-not-expose\n');
  writeFileEnsure(path.join(root, '.shark/notes.md'), '# Denied dir with allowed .md ext\n');
  writeFileEnsure(path.join(root, 'cmd/shark/main.go'), 'package main\nfunc main() {}\n');
  writeFileEnsure(path.join(parentDir, 'escape.md'), '# Outside project root\n');
  writeFileEnsure(path.join(root, 'docs/plan/spec.md'), ADVERSARIAL_SPEC_MD);
  writeFileEnsure(path.join(root, 'docs/plan/editable.md'), '# Editable\nInitial line.\n');

  runShark(sharkBin, root, dbPath, ['create', 'epic', 'E2E Epic', '--key=E01']);
  runShark(sharkBin, root, dbPath, ['create', 'feature', 'E01', 'E2E Feature', '--key=E01-F01']);
  runShark(sharkBin, root, dbPath, ['create', 'task', 'E01', 'F01', 'Adversarial Task', '--key=T-E01-F01-001', '--file=docs/plan/spec.md']);
  runShark(sharkBin, root, dbPath, ['create', 'task', 'E01', 'F01', 'Blocked Sprint Task', '--key=T-E01-F01-002']);
  runShark(sharkBin, root, dbPath, ['status', 'set', 'T-E01-F01-002', 'blocked', '--force', '--reason=Seed blocked sprint task']);

  // Seed EVIL_NOTE first with >1s gap so newest-first ordering places it strictly
  // behind "Show more" (SQLite CURRENT_TIMESTAMP has 1s granularity, no id tie-break).
  runShark(sharkBin, root, dbPath, ['notes', 'add', 'T-E01-F01-001', '--type=comment', EVIL_NOTE]);
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 1100);
  for (let i = 1; i <= 5; i++) {
    runShark(sharkBin, root, dbPath, ['notes', 'add', 'T-E01-F01-001', '--type=comment', `Seed note ${i}`]);
  }

  const start = new Date(Date.now() - 86_400_000).toISOString().slice(0, 10);
  const end = new Date(Date.now() + 6 * 86_400_000).toISOString().slice(0, 10);
  runShark(sharkBin, root, dbPath, ['sprint', 'create', 'E2E Sprint', `--start=${start}`, `--end=${end}`, '--goal=Verify viewer delegation']);
  runShark(sharkBin, root, dbPath, ['sprint', 'add', 'S001', 'T-E01-F01-001']);
  runShark(sharkBin, root, dbPath, ['sprint', 'add', 'S001', 'T-E01-F01-002']);
  runShark(sharkBin, root, dbPath, ['sprint', 'start', 'S001']);

  return { root, dbPath, escapePath: path.join(parentDir, 'escape.md') };
}

async function startViewerFixture() {
  const { sharkBin, serverBin, ownedDir } = resolveBinaries();
  let parentDir = null;
  let child = null;
  const cleanup = async () => {
    if (child && child.exitCode === null && child.signalCode === null) {
      await new Promise((res) => {
        const timer = setTimeout(() => {
          try { child.kill('SIGKILL'); } catch { /* already exited */ }
        }, 3000);
        child.once('exit', () => { clearTimeout(timer); res(); });
        child.kill('SIGTERM');
      });
    }
    if (parentDir) fs.rmSync(parentDir, { recursive: true, force: true });
    if (ownedDir) fs.rmSync(ownedDir, { recursive: true, force: true });
  };
  try {
    parentDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shark-e2e-proj-'));
    const { root, dbPath, escapePath } = seedProject(sharkBin, parentDir);
    const port = await findFreePort();
    const baseURL = `http://127.0.0.1:${port}`;

    child = spawn(serverBin, [], {
      cwd: root,
      env: cleanEnv({ PORT: String(port), SHARK_DB_BACKEND: 'sqlite', SHARK_DB_URL: dbPath }),
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let serverStderr = '';
    child.stderr.on('data', (chunk) => { serverStderr += chunk.toString(); });

    await waitForHealth(baseURL).catch((err) => {
      throw new Error(`viewer failed to start: ${err.message}\n${serverStderr}`);
    });

    return { baseURL, root, dbPath, escapePath, sharkBin, stop: cleanup, runShark: (args) => runShark(sharkBin, root, dbPath, args) };
  } catch (err) {
    await cleanup();
    throw err;
  }
}

async function attachPageGuards(page, baseURL) {
  const pageErrors = [];
  const consoleErrors = [];
  const offOriginRequests = [];
  const cspViolations = [];
  const notFoundURLs = [];

  await page.exposeFunction('__sharkRecordCSP', (v) => cspViolations.push(v));
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => {
      window.__sharkRecordCSP({
        directive: e.violatedDirective,
        blockedURI: e.blockedURI,
        sourceFile: e.sourceFile,
      });
    });
  });

  page.on('pageerror', (err) => pageErrors.push(err.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(`${msg.text()} @ ${msg.location()?.url || ''}`);
  });
  page.on('response', (resp) => {
    if (resp.status() >= 400) notFoundURLs.push(`${resp.status()} ${resp.url()}`);
  });
  page.on('request', (req) => {
    const url = req.url();
    if (url.startsWith(baseURL) || url.startsWith('data:') || url.startsWith('blob:')) return;
    offOriginRequests.push(url);
  });

  const assertClean = async () => {
    await page.evaluate(() => new Promise((r) => setTimeout(r, 0)));
    const problems = [];
    if (pageErrors.length) problems.push(`pageerror: ${JSON.stringify(pageErrors)}`);
    if (consoleErrors.length) problems.push(`console.error: ${JSON.stringify(consoleErrors)} (http>=400: ${JSON.stringify(notFoundURLs)})`);
    if (cspViolations.length) problems.push(`securitypolicyviolation: ${JSON.stringify(cspViolations)}`);
    if (offOriginRequests.length) problems.push(`off-origin requests: ${JSON.stringify(offOriginRequests)}`);
    if (problems.length) throw new Error(`Browser guard violations:\n${problems.join('\n')}`);
  };

  return { assertClean };
}

async function waitForAppReady(page) {
  await page.locator('#sidebar-content [data-key="E01"]').waitFor({ state: 'visible' });
}

async function openTaskInSidebar(page, taskKey) {
  const epicNode = page.locator('#sidebar-content [data-key="E01"]');
  await epicNode.waitFor({ state: 'visible' });
  const taskNode = page.locator(`#sidebar-content [data-key="${taskKey}"]`);
  const featNode = page.locator('#sidebar-content [data-key="E01-F01"]');
  if (!(await featNode.isVisible().catch(() => false))) {
    const epicArrow = epicNode.locator('.tree-arrow');
    if (await epicArrow.count()) {
      await epicArrow.click();
    } else {
      await epicNode.click();
    }
  }
  await featNode.waitFor({ state: 'visible' });
  if (!(await taskNode.isVisible().catch(() => false))) {
    const featArrow = featNode.locator('.tree-arrow');
    if (await featArrow.count()) {
      await featArrow.click();
    } else {
      await featNode.click();
    }
  }
  await taskNode.waitFor({ state: 'visible' });
  await taskNode.click();
}

module.exports = { EVIL_NOTE, startViewerFixture, attachPageGuards, waitForAppReady, openTaskInSidebar };
