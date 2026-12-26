'use strict';
// Checks the JavaScript vendored into the web viewer against npm's security
// advisories. npm audit and Dependabot cannot see these files, because they are
// copied into the repo instead of installed. Fails closed: a network or parse
// error is a failure, never a pass.

const fs = require('node:fs');
const path = require('node:path');

const ADVISORY_URL = 'https://registry.npmjs.org/-/npm/v1/security/advisories/bulk';
const ATTEMPTS = 3;
// `| `file.js` | `package` | `1.2.3` |` rows, in both tables of VENDOR.md.
const ROW = /^\|\s*`([^`]+\.js)`\s*\|\s*`([^`]+)`\s*\|\s*`(\d+\.\d+\.\d+(?:[-+][\w.+-]+)?)`\s*\|/;
const HEADER = /^\|\s*(File\s*\||:?-)/;

// Every line with a `|` must be readable: a skipped row is a package nobody checks.
function readInventory(dir) {
  const lines = fs.readFileSync(path.join(dir, 'VENDOR.md'), 'utf8').split('\n').map((line) => line.trim());
  return lines.filter((line) => line.includes('|') && !HEADER.test(line)).map((line) => {
    const match = line.match(ROW);
    if (!match) throw new Error(`cannot read this VENDOR.md row: ${line}`);
    const [, file, pkg, version] = match;
    return { file, pkg, version };
  });
}

// A vendored bundle can contain its own copy of a sanitizer or KaTeX that no
// package version reveals (mermaid 10.9.8 contained DOMPurify 3.4.2).
function findUndeclared(dir, inventory) {
  const problems = [];
  for (const file of fs.readdirSync(dir).filter((name) => name.endsWith('.js'))) {
    const declared = inventory.filter((row) => row.file === file);
    if (!declared.length) problems.push(`${file} has no row in VENDOR.md`);
    const source = fs.readFileSync(path.join(dir, file), 'utf8');
    for (const version of new Set([...source.matchAll(/DOMPurify (\d+\.\d+\.\d+)/g)].map((m) => m[1]))) {
      if (!declared.some((row) => row.pkg === 'dompurify' && row.version === version)) {
        problems.push(`${file} contains DOMPurify ${version}, which VENDOR.md does not list`);
      }
    }
    if (source.includes('KaTeX parse error') && !declared.some((row) => row.pkg === 'katex')) {
      problems.push(`${file} contains KaTeX, which VENDOR.md does not list`);
    }
  }
  return problems;
}

async function fetchAdvisories(packages) {
  for (let attempt = 1; ; attempt++) {
    try {
      const res = await fetch(ADVISORY_URL, {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify(packages),
        signal: AbortSignal.timeout(20_000),
      });
      if (!res.ok) throw new Error(`npm advisory API returned HTTP ${res.status}`);
      const body = await res.json();
      // npm replies with { package: [advisories] }, and {} when there are none.
      if (!body || Array.isArray(body) || typeof body !== 'object' || !Object.values(body).every(Array.isArray)) {
        throw new Error('unexpected npm advisory response');
      }
      return body;
    } catch (err) {
      if (attempt === ATTEMPTS) throw err;
      await new Promise((resolve) => setTimeout(resolve, attempt * 2000));
    }
  }
}

async function main() {
  const dir = process.argv[2] || path.join(__dirname, '../internal/viewer/assets/vendor');
  const inventory = readInventory(dir);
  if (!inventory.length) throw new Error('no packages found in VENDOR.md');

  const packages = {};
  for (const { pkg, version } of inventory) packages[pkg] = [...new Set([...(packages[pkg] || []), version])];

  const problems = findUndeclared(dir, inventory);
  for (const [pkg, advisories] of Object.entries(await fetchAdvisories(packages))) {
    for (const a of advisories) problems.push(`${pkg} ${packages[pkg]}: [${a.severity}] ${a.title} ${a.url}`);
  }
  if (problems.length) throw new Error(`\n  ${problems.join('\n  ')}`);
  console.log(`No known vulnerabilities in ${Object.keys(packages).length} vendored packages.`);
}

main().catch((err) => {
  console.error(`Viewer vendor audit failed: ${err.message}`);
  process.exitCode = 1;
});
