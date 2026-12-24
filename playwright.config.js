// @ts-check
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { defineConfig, chromium } = require('@playwright/test');

function resolveChromiumExecutable() {
  if (process.env.CI) return undefined;
  const expected = chromium.executablePath();
  if (fs.existsSync(expected)) return undefined;
  const cacheDir = path.join(os.homedir(), '.cache', 'ms-playwright');
  if (!fs.existsSync(cacheDir)) return undefined;
  const dirs = fs.readdirSync(cacheDir)
    .filter(d => d.startsWith('chromium-'))
    .sort()
    .reverse();
  for (const dir of dirs) {
    for (const rel of ['chrome-linux64/chrome', 'chrome-linux/chrome']) {
      const candidate = path.join(cacheDir, dir, rel);
      if (fs.existsSync(candidate)) {
        process.stderr.write(`[playwright.config] cached Chromium fallback: ${candidate} (expected ${expected})\n`);
        return candidate;
      }
    }
  }
  return undefined;
}

module.exports = defineConfig({
  testDir: './tests/e2e',
  timeout: 30_000,
  expect: { timeout: 10_000 },
  workers: 1,
  retries: 0,
  reporter: 'list',
  use: {
    browserName: 'chromium',
    headless: true,
    launchOptions: {
      executablePath: resolveChromiumExecutable(),
    },
  },
});
