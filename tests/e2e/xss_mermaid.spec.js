'use strict';

const { test, expect } = require('@playwright/test');
const { EVIL_NOTE, startViewerFixture, attachPageGuards, waitForAppReady, openTaskInSidebar } = require('./viewer_harness');

const EXPECTED_CSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'";

let fixture;
test.beforeAll(async () => {
  fixture = await startViewerFixture();
});
test.afterAll(async () => {
  if (fixture) await fixture.stop();
});

test('XSS, nested <style>, Mermaid SVG, and escaped notes stay safe under strict CSP', async ({ page }) => {
  const guards = await attachPageGuards(page, fixture.baseURL);

  const rootResp = await page.goto(`${fixture.baseURL}/`, { waitUntil: 'networkidle' });
  expect(rootResp.status()).toBe(200);
  expect(rootResp.headers()['content-security-policy']).toBe(EXPECTED_CSP);
  await waitForAppReady(page);

  await openTaskInSidebar(page, 'T-E01-F01-001');

  // Verify Overview notes expansion with apostrophe + <meta http-equiv="refresh">.
  await page.locator('#ev-tab-overview').click();
  const showMore = page.locator('.notes-show-more');
  await expect(showMore).toBeVisible();
  await expect(page.locator('.note-text', { hasText: EVIL_NOTE })).toHaveCount(0);
  await expect(page.locator('meta[http-equiv="refresh"]')).toHaveCount(0);
  expect(page.url().startsWith(fixture.baseURL)).toBe(true);
  await showMore.click();
  await expect(page.locator('.note-text', { hasText: EVIL_NOTE })).toBeVisible();
  await expect(page.locator('meta[http-equiv="refresh"]')).toHaveCount(0);
  expect(page.url().startsWith(fixture.baseURL)).toBe(true);

  // Switch to Spec tab and inspect sanitized Markdown + Mermaid SVG.
  await page.locator('#ev-tab-info').click();
  const mdPane = page.locator('#spec-body');
  await expect(mdPane).toBeVisible();
  await expect(mdPane.locator('.mermaid-viewer svg')).toHaveCount(11);
  await expect(mdPane.locator('.mermaid-error-banner')).toHaveCount(0);
  // Mermaid 13 has no HTML sanitizer, so a hostile label must stay inert.
  await expect(mdPane.locator('.mermaid-viewer img, .mermaid-viewer image')).toHaveCount(0);

  const probe = await page.evaluate(() => {
    const md = document.querySelector('#spec-body');
    const badStyles = Array.from(md.querySelectorAll('style, [style]')).filter(
      (el) => !el.closest('.mermaid-viewer') && !el.closest('.frontmatter-block'),
    );
    const badHandlers = Array.from(md.querySelectorAll('*')).filter((el) =>
      Array.from(el.attributes).some((a) => a.name.toLowerCase().startsWith('on')),
    );
    return {
      xss: window.__xss,
      bodyDisplay: getComputedStyle(document.body).display,
      badStyleCount: badStyles.length,
      badHandlerCount: badHandlers.length,
      hasOverlayProbe: Boolean(document.getElementById('overlay-probe')?.getAttribute('style')),
      scriptTags: md.querySelectorAll('script').length,
      anchors: Array.from(md.querySelectorAll('a')).map((a) => ({
        text: (a.textContent || '').trim(),
        href: a.getAttribute('href'),
      })),
      jsLinks: md.querySelectorAll('a[href^="javascript:"]').length,
    };
  });

  expect(probe.xss).toBeUndefined();
  expect(probe.bodyDisplay).not.toBe('none');
  expect(probe.badStyleCount).toBe(0);
  expect(probe.badHandlerCount).toBe(0);
  expect(probe.hasOverlayProbe).toBe(false);
  expect(probe.scriptTags).toBe(0);
  expect(probe.anchors).toHaveLength(1);
  expect(probe.anchors[0].text).toBe('evil');
  expect(probe.anchors[0].href || '').not.toMatch(/^\s*javascript:/i);
  expect(probe.jsLinks).toBe(0);

  // Boxes use the viewer's palette, not Mermaid's own purple, teal and yellow.
  const accent = 'rgb(77, 119, 255)';
  const node = mdPane.locator('.mermaid-viewer').first().locator('.node rect').first();
  await expect(node).toHaveCSS('fill', 'rgb(30, 34, 43)');
  await expect(node).toHaveCSS('stroke', accent);
  const sequence = mdPane.locator('.mermaid-viewer').nth(2);
  await expect(sequence.locator('rect.actor')).toHaveCount(4);
  for (const actor of await sequence.locator('rect.actor').all()) await expect(actor).toHaveCSS('stroke', accent);
  await expect(sequence.locator('rect.note')).toHaveCSS('fill', 'rgb(37, 42, 53)');
  const subgraph = mdPane.locator('.mermaid-viewer').nth(3).locator('.cluster rect').first();
  await expect(subgraph).toHaveCSS('fill', 'rgb(13, 15, 18)');
  await expect(subgraph).toHaveCSS('stroke', 'rgb(138, 143, 158)');
  // Git branches keep different colours.
  const commits = mdPane.locator('.mermaid-viewer').nth(4).locator('circle');
  const commitFills = await commits.evaluateAll((els) => els.map((el) => getComputedStyle(el).fill));
  expect(new Set(commitFills).size).toBeGreaterThan(1);

  // Class, ER and requirement boxes share one outline colour.
  for (const index of [5, 6]) {
    const boxes = mdPane.locator('.mermaid-viewer').nth(index).locator('.node .outer-path');
    await expect(boxes).toHaveCount(2);
    for (const box of await boxes.all()) await expect(box).toHaveCSS('stroke', accent);
  }
  await expect(mdPane.locator('.mermaid-viewer').nth(9).locator('.node .outer-path').first()).toHaveCSS('stroke', accent);
  // json diagrams use the page border colour, which is almost invisible, without the list.
  await expect(mdPane.locator('.mermaid-viewer').nth(10).locator('.json-box-outline').first())
    .not.toHaveCSS('stroke', 'rgb(42, 47, 61)');
  // The other types that rely on the list must keep it too.
  const needList = ['yaml\na: 1', 'mindmap\n  root', 'timeline\n  2026 : a', 'kanban\n  todo[Todo]',
    'pie\n  "A": 1', 'treemap-beta\n"A": 1', 'venn-beta\n  set A'];
  const missingList = await page.evaluate(async (sources) => {
    const { mermaidRenderOptions } = await import('/assets/js/markdown-mermaid.js');
    return sources.filter((source) => mermaidRenderOptions(source));
  }, needList);
  expect(missingList).toEqual([]);
  // A diagram cannot switch to a light theme, which is unreadable on the dark page,
  // and its own dark text colour does not reach the dark actor boxes.
  const branchBox = (index) => mdPane.locator('.mermaid-viewer').nth(index).locator('.branchLabelBkg').nth(1);
  const darkFill = await branchBox(4).evaluate((el) => getComputedStyle(el).fill);
  await expect(branchBox(7)).toHaveCSS('fill', darkFill);
  await expect(mdPane.locator('.mermaid-viewer').nth(8).locator('text.actor').first()).toHaveCSS('fill', 'rgb(232, 234, 240)');

  // The viewer's own controls must work on the SVG Mermaid produces.
  const diagram = mdPane.locator('.mermaid-viewer').first();
  await expect(diagram).toHaveAttribute('data-pan-zoom-ready', 'true');
  const zoom = async (el) => Number(await el.getAttribute('data-zoom'));
  const fitted = await zoom(diagram);
  expect(fitted).toBeGreaterThan(0);
  await diagram.locator('.mermaid-zoom-in').click();
  await expect.poll(() => zoom(diagram)).toBeGreaterThan(fitted);
  await diagram.locator('.mermaid-reset').click();
  await expect.poll(() => zoom(diagram)).toBeCloseTo(fitted, 3);
  await diagram.locator('.mermaid-maximize').click();
  await expect(page.locator('.mermaid-overlay svg')).toBeVisible();
  await page.locator('.mermaid-overlay-close').click();
  await expect(page.locator('.mermaid-overlay')).toHaveCount(0);

  await guards.assertClean();
});
