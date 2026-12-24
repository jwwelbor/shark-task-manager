'use strict';

const { test, expect } = require('@playwright/test');
const { startViewerFixture, attachPageGuards, waitForAppReady, openTaskInSidebar } = require('./viewer_harness');

let fixture;
test.beforeAll(async () => {
  fixture = await startViewerFixture();
});
test.afterAll(async () => {
  if (fixture) await fixture.stop();
});

test('delegated sprint selection fires once and UI workflow transition persists atomically', async ({ page }) => {
  const guards = await attachPageGuards(page, fixture.baseURL);

  await page.goto(`${fixture.baseURL}/`, { waitUntil: 'networkidle' });
  await waitForAppReady(page);

  // Open Sprint view and verify single delegated click & Enter routing.
  await page.locator('#header-sprint-btn').click();
  const drawer = page.locator('#content [data-sprint-drawer-for]');
  await expect(drawer).toBeVisible();
  const initialKey = await drawer.getAttribute('data-sprint-drawer-for');
  const clickKey = initialKey === 'T-E01-F01-001' ? 'T-E01-F01-002' : 'T-E01-F01-001';
  const enterKey = initialKey;

  const row1 = page.locator(`#content [data-sprint-item-key="${clickKey}"]`).first();
  const row2 = page.locator(`#content [data-sprint-item-key="${enterKey}"]`).first();
  await expect(row1).toBeVisible();
  await expect(row2).toBeVisible();

  let histCalls1 = 0;
  const onReq1 = (r) => {
    if (r.url().includes(`/api/v1/viewer/history/${clickKey}`)) histCalls1++;
  };
  page.on('request', onReq1);
  await row1.click();
  await expect(page.locator(`#content [data-sprint-drawer-for="${clickKey}"]`)).toBeVisible();
  await page.waitForTimeout(250);
  page.off('request', onReq1);
  expect(histCalls1).toBe(1);

  let histCalls2 = 0;
  const onReq2 = (r) => {
    if (r.url().includes(`/api/v1/viewer/history/${enterKey}`)) histCalls2++;
  };
  page.on('request', onReq2);
  await row2.press('Enter');
  await expect(page.locator(`#content [data-sprint-drawer-for="${enterKey}"]`)).toBeVisible();
  await page.waitForTimeout(250);
  page.off('request', onReq2);
  expect(histCalls2).toBe(1);

  // Switch back to Dashboard, open T-E01-F01-001, and submit a valid transition (proves F2/H2).
  await page.locator('#header-dashboard-btn').click();
  await openTaskInSidebar(page, 'T-E01-F01-001');
  await page.locator('#ev-tab-info').click();

  const panel = page.locator('#entity-mutation-panel');
  await expect(panel).toBeVisible();
  await panel.locator('summary').click();

  const transitionBtn = panel.locator('[data-target-status]').first();
  await expect(transitionBtn).toBeVisible();
  const targetStatus = await transitionBtn.getAttribute('data-target-status');
  expect(targetStatus).toBeTruthy();

  const [txReq, txResp] = await Promise.all([
    page.waitForRequest((r) => r.url().includes('/api/v1/viewer/tasks/T-E01-F01-001/transition') && r.method() === 'POST'),
    page.waitForResponse((r) => r.url().includes('/api/v1/viewer/tasks/T-E01-F01-001/transition') && r.request().method() === 'POST'),
    transitionBtn.click(),
  ]);
  expect(txReq.headers()['x-shark-token']).toMatch(/^[0-9a-f]{64}$/);
  expect(txResp.status()).toBe(200);

  // Verify badge, history tab, and scratch SQLite DB state updated atomically.
  await expect(page.locator('#content .status-badge').first()).toContainText(targetStatus.replace(/_/g, ' '), { ignoreCase: true });
  await page.locator('#ev-tab-transitions').click();
  await expect(page.locator('#content .history-table')).toContainText(targetStatus.replace(/_/g, ' '), { ignoreCase: true });

  const taskJSON = JSON.parse(fixture.runShark(['get', 'T-E01-F01-001', '--json']));
  expect(taskJSON.status).toBe(targetStatus);

  await guards.assertClean();
});
