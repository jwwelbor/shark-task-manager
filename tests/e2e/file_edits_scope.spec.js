'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { test, expect } = require('@playwright/test');
const { startViewerFixture, attachPageGuards, waitForAppReady } = require('./viewer_harness');

let fixture;
test.beforeAll(async () => {
  fixture = await startViewerFixture();
});
test.afterAll(async () => {
  if (fixture) await fixture.stop();
});

test('UI Markdown edit persists via CSRF PUT and denied paths return 403 untouched', async ({ page }) => {
  const guards = await attachPageGuards(page, fixture.baseURL);

  await page.goto(`${fixture.baseURL}/`, { waitUntil: 'networkidle' });
  await waitForAppReady(page);

  // Open docs/plan/editable.md via sidebar folder browser.
  await page.locator('#sidebar-content [data-folder-path="docs"]').click();
  await page.locator('.folder-file-item[data-folder-path="docs/plan"]').click();
  await page.locator('.folder-file-item[data-file-path="docs/plan/editable.md"]').click();

  const editBtn = page.locator('#ev-edit-btn');
  await expect(editBtn).toBeEnabled();
  await editBtn.click();

  const updatedText = '# Editable\nUpdated via Playwright E2E.\n';
  await page.locator('#edit-textarea').fill(updatedText);

  const [editReq, editResp] = await Promise.all([
    page.waitForRequest((r) => r.url().includes('/api/v1/edit/file') && r.method() === 'PUT'),
    page.waitForResponse((r) => r.url().includes('/api/v1/edit/file') && r.request().method() === 'PUT'),
    page.locator('#edit-save-btn').click(),
  ]);
  expect(editReq.headers()['x-shark-token']).toMatch(/^[0-9a-f]{64}$/);
  expect(editResp.status()).toBe(200);

  const diskPath = path.join(fixture.root, 'docs/plan/editable.md');
  expect(fs.readFileSync(diskPath, 'utf8')).toBe(updatedText);

  // Reload and confirm persistence in UI.
  await page.reload({ waitUntil: 'networkidle' });
  await waitForAppReady(page);
  await page.locator('#sidebar-content [data-folder-path="docs"]').click();
  await page.locator('.folder-file-item[data-folder-path="docs/plan"]').click();
  await page.locator('.folder-file-item[data-file-path="docs/plan/editable.md"]').click();
  await expect(page.locator('#content')).toContainText('Updated via Playwright E2E.');

  // Probe scope enforcement using page.request.put (no Chromium console.error on 403).
  const csrfToken = await page.locator('meta[name="shark-csrf-token"]').getAttribute('content');
  const headers = {
    Origin: fixture.baseURL,
    'Content-Type': 'application/json',
    'X-Shark-Token': csrfToken,
  };

  // Positive control: same client & token succeeds on allowed .md.
  const controlResp = await page.request.put(`${fixture.baseURL}/api/v1/edit/file`, {
    headers,
    data: { path: 'docs/plan/editable.md', content: updatedText },
  });
  expect(controlResp.status()).toBe(200);

  const deniedTargets = [
    { rel: '.sharkconfig.json', disk: path.join(fixture.root, '.sharkconfig.json') },
    { rel: '.env', disk: path.join(fixture.root, '.env') },
    { rel: '.shark/notes.md', disk: path.join(fixture.root, '.shark/notes.md') },
    { rel: 'cmd/shark/main.go', disk: path.join(fixture.root, 'cmd/shark/main.go') },
    { rel: '../escape.md', disk: fixture.escapePath },
  ];
  for (const target of deniedTargets) {
    const before = fs.readFileSync(target.disk, 'utf8');
    const resp = await page.request.put(`${fixture.baseURL}/api/v1/edit/file`, {
      headers,
      data: { path: target.rel, content: 'pwned\n' },
    });
    expect(resp.status(), `denied edit ${target.rel}`).toBe(403);
    const bodyText = (await resp.text()).toLowerCase();
    expect(bodyText, `403 body for ${target.rel} should reflect path scope`).not.toContain('csrf');
    expect(fs.readFileSync(target.disk, 'utf8'), `${target.rel} untouched on disk`).toBe(before);
  }

  await guards.assertClean();
});
