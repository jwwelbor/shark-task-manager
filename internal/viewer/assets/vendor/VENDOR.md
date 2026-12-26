# Vendored Frontend Assets

All JavaScript libraries loaded by `internal/viewer/assets/viewer.html` are vendored locally and embedded into the Go binary via `//go:embed assets/vendor/*.js` (`var VendorFS embed.FS` in `internal/viewer/assets.go`). Zero runtime CDN requests are made.

Note: `//go:embed assets/vendor/*.js` intentionally excludes this `VENDOR.md` file from the embedded filesystem and from HTTP serving at `/assets/vendor/`.

| File | Package | Version | License | Upstream URL | SHA-256 |
|------|---------|---------|---------|--------------|---------|
| `marked.min.js` | `marked` | `15.0.12` | MIT | `https://cdn.jsdelivr.net/npm/marked@15.0.12/marked.min.js` | `3e7e7d7feb3e5d58cb6c804f68ab5c24cc7e5eb6270fd6e5cbb9124739217d0c` |
| `purify.min.js` | `dompurify` | `3.5.2` | MPL-2.0 OR Apache-2.0 | `https://cdn.jsdelivr.net/npm/dompurify@3.5.2/dist/purify.min.js` | `4393b00a2550753ce7ea2b54034f88d9a0759242af9d28c4315823ee52aaf4f9` |
| `mermaid.min.js` | `mermaid` | `13.0.0` | MIT | `https://cdn.jsdelivr.net/npm/mermaid@13.0.0/dist/mermaid.min.js` | `bf855332d909c8a5ec994c173e012110dea009ff1fc5d562cd736a76d4971bc5` |
| `svg-pan-zoom.min.js` | `svg-pan-zoom` | `3.6.2` | BSD-2-Clause | `https://cdn.jsdelivr.net/npm/svg-pan-zoom@3.6.2/dist/svg-pan-zoom.min.js` | `9c8fc41b3359e699990766dd7a943595d234a80c880a90dfc14b920a273b99d8` |

## Third-Party Code Inside the Vendored Files

Mermaid 13 contains code copied from these packages, listed in the notices at the top of `mermaid.min.js`. `make audit-viewer-vendor` checks both tables in this file against npm's security advisories, so keep both current.

| File | Contains | Version |
|------|----------|---------|
| `mermaid.min.js` | `d3-sankey` | `0.12.3` |
| `mermaid.min.js` | `d3-array` | `2.12.1` |
| `mermaid.min.js` | `d3-shape` | `1.3.7` |
| `mermaid.min.js` | `d3-hierarchy` | `3.1.2` |
| `mermaid.min.js` | `d3-format` | `3.1.2` |
| `mermaid.min.js` | `fmin` | `0.0.4` |
| `mermaid.min.js` | `@upsetjs/venn.js` | `2.0.0` |

The notices give no version for `@braintree/sanitize-url`, `zenuml-core` or `mermaid-ascii`, so the audit does not cover those three.

Mermaid 13 has no HTML sanitizer: it draws labels as SVG text and escapes them. `tests/e2e/xss_mermaid.spec.js` checks this with hostile labels. Math (`$$...$$`) and HTML such as `<span style=...>`, which Mermaid 10 rendered in labels, now appear as plain text.

## Updating a Vendored Asset

1. Download the exact pinned version from the upstream URL above.
2. Verify `sha256sum <file>` and update both tables in this file, including any third-party code inside the new file.
3. Run `make audit-viewer-vendor`, `make test-viewer-e2e` and `make fmt && make lint && make test`.
4. Verify in a browser with external network access disabled that markdown, frontmatter tables, and mermaid diagrams render cleanly and `<img src=x onerror="window.__xss=1">` executes no JavaScript.

## Route Note

`/assets/vendor/` supersedes the unimplemented `/static/vendor/` path from `ADR-E27-006` (`docs/plan/E27-shark-status-viewer-local-web-dashboard/architecture.md`) to match the actual `internal/viewer/assets/` layout.
