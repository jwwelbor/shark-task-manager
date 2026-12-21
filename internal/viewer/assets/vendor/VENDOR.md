# Vendored Frontend Assets

All JavaScript libraries loaded by `internal/viewer/assets/viewer.html` are vendored locally and embedded into the Go binary via `//go:embed assets/vendor/*.js` (`var VendorFS embed.FS` in `internal/viewer/assets.go`). Zero runtime CDN requests are made.

Note: `//go:embed assets/vendor/*.js` intentionally excludes this `VENDOR.md` file from the embedded filesystem and from HTTP serving at `/assets/vendor/`.

| File | Package | Version | License | Upstream URL | SHA-256 |
|------|---------|---------|---------|--------------|---------|
| `marked.min.js` | `marked` | `15.0.12` | MIT | `https://cdn.jsdelivr.net/npm/marked@15.0.12/marked.min.js` | `3e7e7d7feb3e5d58cb6c804f68ab5c24cc7e5eb6270fd6e5cbb9124739217d0c` |
| `purify.min.js` | `dompurify` | `3.5.2` | MPL-2.0 OR Apache-2.0 | `https://cdn.jsdelivr.net/npm/dompurify@3.5.2/dist/purify.min.js` | `4393b00a2550753ce7ea2b54034f88d9a0759242af9d28c4315823ee52aaf4f9` |
| `mermaid.min.js` | `mermaid` | `10.9.8` | MIT | `https://cdn.jsdelivr.net/npm/mermaid@10.9.8/dist/mermaid.min.js` | `8d607d7ef1d077a8aa202e18e62212bfa992c68bfeabc5cf45d51a128fe6675d` |
| `svg-pan-zoom.min.js` | `svg-pan-zoom` | `3.6.2` | BSD-2-Clause | `https://cdn.jsdelivr.net/npm/svg-pan-zoom@3.6.2/dist/svg-pan-zoom.min.js` | `9c8fc41b3359e699990766dd7a943595d234a80c880a90dfc14b920a273b99d8` |

## Updating a Vendored Asset

1. Download the exact pinned version from the upstream URL above.
2. Verify `sha256sum <file>` and update the table in this file.
3. Run `make fmt && make lint && make test`.
4. Verify in a browser with external network access disabled that markdown, frontmatter tables, and mermaid diagrams render cleanly and `<img src=x onerror="window.__xss=1">` executes no JavaScript.

## Route Note

`/assets/vendor/` supersedes the unimplemented `/static/vendor/` path from `ADR-E27-006` (`docs/plan/E27-shark-status-viewer-local-web-dashboard/architecture.md`) to match the actual `internal/viewer/assets/` layout.
