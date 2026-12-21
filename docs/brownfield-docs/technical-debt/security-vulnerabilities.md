# Security Vulnerabilities & Risk Assessment

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:58:00-06:00

This security assessment evaluates the actual Go source code, embedded web viewer (`viewer.html`), HTTP server, subprocess execution, file I/O, and dependency manifest. *(Note: `govulncheck` is not installed in the local toolchain; dependency CVE screening should be added to `.github/workflows/ci.yml`.)*

---

## Findings Summary

| ID | Vulnerability / Weakness | OWASP / CWE | Severity | Evidence |
|---|---|---|---|---|
| **SEC-01** | Stored XSS via unsanitized `marked.parse` into `innerHTML` | A03 Injection / CWE-79 | **Critical** | `internal/viewer/assets/viewer.html:5823-5830` |
| **SEC-02** | Cross-Origin CSRF on unauthenticated `POST` mutation endpoints | A01 Broken Access Control / CWE-352 | **Critical** | `internal/api/viewer/cors.go:53-62`, `internal/viewer/server/server.go:121-130` |
| **SEC-03** | Unrestricted file read & write scope inside `projectRoot` | A01 Broken Access Control / CWE-73 | **Critical** | `internal/services/edit_service.go`, `internal/services/viewer_service.go:2158,2833` |
| **SEC-04** | Unpinned external CDN scripts without Subresource Integrity (SRI) | A08 Software & Data Integrity / CWE-829 | **High** | `internal/viewer/assets/viewer.html:6-8` |
| **SEC-05** | Zero authentication & permissive any-port localhost CORS | A07 Identification & Auth / CWE-306 | **High** | `internal/viewer/server/server.go`, `internal/api/viewer/cors.go:67-75` |
| **SEC-06** | Missing `ProjectRoot` path-containment check in `fileops.EntityFileWriter` | A01 Broken Access Control / CWE-22 | **Medium** | `internal/fileops/writer.go` |
| **SEC-07** | Hardcoded plaintext OTLP gRPC (`WithInsecure()`) | A02 Cryptographic Failures / CWE-319 | **Medium** | `internal/observability/provider.go:187,225` |
| **SEC-08** | Unsafe `StartServer` default (`:8080` all interfaces), missing HTTP timeouts & uncapped core API bodies | A05 Security Misconfiguration / CWE-400 | **Medium** | `internal/viewer/server/server.go:154-166`, `internal/api/{epic,feature,task}_handler.go` |
| **SEC-09** | Missing `govulncheck` CVE scanning in CI + outdated `sqlite`/`otel` modules | A06 Vulnerable Components | **Medium** | `.github/workflows/ci.yml`, `go.mod` |
| **SEC-10** | Windows subprocess/symlink parity gaps (`Setpgid` & `O_NOFOLLOW`) | CWE-59 / Resource Exhaustion | **Low** | `internal/runner/dispatcher_other.go`, `internal/gitutil/command_windows.go`, `internal/inlineattest/keys_windows.go` |

---

## Detailed Findings

### SEC-01 — Stored XSS in Embedded Web Viewer (**Critical**)
- **Location:** `internal/viewer/assets/viewer.html:5827-5829`
  ```javascript
  mdDiv.innerHTML = renderFrontmatterTable(frontmatter) + marked.parse(body);
  // ...
  mdDiv.innerHTML = marked.parse(rawContent);
  ```
- **Analysis:** `marked.parse(...)` emits raw HTML tags intact without sanitization (no DOMPurify). While `mermaid.initialize` properly sets `securityLevel: 'strict'` (line 5556) and property tables call `escapeHtml`, any markdown document in `docs/plan/` (for example from a cloned repo, PR branch, or AI-generated spec) containing `<img src=x onerror="...">` executes arbitrary JavaScript inside the viewer's origin.
- **Exploit Chain:** Combined with **SEC-03** (`PUT /api/v1/edit/file`), viewing a malicious markdown file while `shark web` is running achieves **arbitrary file overwrite inside the repository** (e.g., `.git/hooks/post-checkout`, `.sharkconfig.json`, or source code) — escalating Stored XSS to **local Remote Code Execution (RCE)**.
- **Fix:** Bundle DOMPurify locally (alongside vendored `marked`), sanitize every `marked.parse(...)` result via `DOMPurify.sanitize(...)`, and add a strict `Content-Security-Policy` header on `GET /{$}` (`default-src 'self'; script-src 'self'`).

### SEC-02 — Cross-Origin CSRF on Unauthenticated `POST` Mutations (**Critical**)
- **Location:** `internal/api/viewer/cors.go:53-62`, `internal/viewer/server/server.go:121-130`, `internal/api/{epic,feature,task,question}_handler.go`
- **Analysis:**
  1. `WithLocalCORS` still invokes `next.ServeHTTP(w, r)` when a non-local `Origin` header is present on non-`OPTIONS` requests, relying only on the browser blocking response reads.
  2. `/api/v1/{epics,features,tasks,questions}` do not even pass through `WithLocalCORS`.
  3. Neither `internal/api` nor `internal/api/viewer` verifies `Content-Type: application/json` before calling `json.NewDecoder(r.Body)`.
- **Impact:** Any website visited in the developer's browser while `shark web` or `cmd/server` is running on `127.0.0.1:7777` or `127.0.0.1:8080` can issue a simple cross-origin `POST` (`Content-Type: text/plain`, `mode: 'no-cors'`) to transition tasks, add notes, create/delete relationships, or resolve questions without triggering a CORS preflight.
- **Fix:** Reject requests with a non-empty `Origin` header not matching the exact server origin (`http://127.0.0.1:<port>` / `http://localhost:<port>`), enforce `Content-Type: application/json` on all mutating endpoints, and require a per-session random CSRF/API token injected into `viewer.html` on server startup.

### SEC-03 — Unrestricted File Read/Write Scope Within `projectRoot` (**Critical**)
- **Location:** `internal/services/edit_service.go`, `internal/services/viewer_service.go:2158,2833`
- **Analysis:** `EditService.WriteFile` has strong path-traversal and symlink-escape defenses (`isContained` + `filepath.EvalSymlinks` + atomic temp-file rename). However, **inside** `projectRoot` there is **zero path or extension allowlist/denylist**.
- **Impact:** Any caller of `PUT /api/v1/edit/file` or `GET /api/v1/viewer/file/{path...}` can read `.env`, `.sharkconfig.json`, or Turso auth token files, and can overwrite `.git/hooks/*`, `shark-tasks.db`, `Makefile`, or `.sharkconfig.json`.
- **Fix:** Restrict `PUT /api/v1/edit/file` to configured documentation roots (e.g. `docs/`, `shark-data/overrides/`) and `.md`/`.yaml` extensions, and explicitly deny `.git/`, `.shark/`, `.env*`, `*.db*`, and `.sharkconfig.json` on both read and write viewer endpoints.

### SEC-04 — Unpinned CDN Scripts Without Subresource Integrity (**High**)
- **Location:** `internal/viewer/assets/viewer.html:6-8`
- **Analysis:** Loads `https://cdn.jsdelivr.net/npm/marked/marked.min.js` (unpinned `@latest`), `mermaid@10`, and `svg-pan-zoom@3.6.2` without `integrity="sha384-..."` or `crossorigin="anonymous"`.
- **Impact:** Any compromise of the CDN or upstream npm `marked` package immediately injects arbitrary JS into every developer's local `shark web` session. Also degrades offline usage.
- **Fix:** Vendor pinned minified bundles into `internal/viewer/assets/` and serve via `//go:embed`, eliminating all external runtime CDN requests.

### SEC-05 — Zero Authentication & Any-Port Localhost CORS (**High**)
- **Location:** `internal/viewer/server/server.go`, `internal/api/viewer/cors.go:67-75`
- **Analysis:** Zero authentication across all 40+ HTTP routes; `WithLocalCORS` trusts *any* `localhost:<port>` or `127.0.0.1:<port>` origin (so any local dev server or malicious HTML served on another port gets full read/write CORS access, including `PUT /api/v1/edit/file`).
- **Fix:** Issue a per-run random bearer/CSRF token (passed via URL fragment or injected into `GET /{$}`), and restrict CORS to the exact listening origin (or remove cross-port CORS unless explicitly configured).

### SEC-06 through SEC-10 — Medium & Low Security Controls
- **SEC-06 (`internal/fileops/writer.go`):** `EntityFileWriter.resolvePaths` accepts arbitrary absolute paths or `..` relative paths without `filepath.IsLocal` / `ProjectRoot` containment; `Force: true` calls `os.Remove` followed by non-atomic `os.WriteFile(..., 0644)` when `UseAtomicWrite` is false.
- **SEC-07 (`internal/observability/provider.go:187,225`):** `otlptracegrpc.WithInsecure()` and `otlpmetricgrpc.WithInsecure()` are hardcoded even when `OTEL_EXPORTER_OTLP_ENDPOINT` points to a non-loopback host, transmitting trace/metric payloads in plaintext.
- **SEC-08 (`internal/viewer/server/server.go:154-166`, `internal/api/*`):** `StartServer` defaults empty `opts.Addr` to `":8080"` (`0.0.0.0`) instead of `"127.0.0.1:8080"`; `http.Server` sets no `ReadHeaderTimeout` / `ReadTimeout` / `WriteTimeout`; `/api/v1/{epics,features,tasks}` handlers lack `http.MaxBytesReader`.
- **SEC-09 (`.github/workflows/ci.yml`):** No automated `govulncheck ./...` job runs in CI.
- **SEC-10 (Windows builds):** Process-group kill (`Setpgid: true` + `SIGKILL -pid`) and `O_NOFOLLOW` / `0600` enforcement exist on Unix (`dispatcher_unix.go`, `gitutil/command_unix.go`, `inlineattest/keys_unix.go`, `attemptjournal/lock_unix.go`), while Windows falls back to single-process `.Kill()` and omits `O_NOFOLLOW`.

---

## Verified Strong Security Controls (Strengths to Preserve)

- **SQL Injection Defense:** 100% parameterized `database/sql` queries across all 25 repository subpackages; `cmd/dbdump/main.go:108-114` safely quotes identifiers with `quoteIdent`; FTS5 query builder (`internal/repository/search/repository.go`) quotes/escapes tokens and binds via `?`.
- **Subprocess Command Injection Defense:** Zero `sh -c` calls in production code (`internal/runner/`, `internal/gitutil/`, `internal/routing/inventory/`); explicit argv slices, NUL-byte rejection, leading-`-` guard (`--`), 256 KiB bounded pipe capture, and `-c core.fsmonitor=false` on git candidate hashing.
- **Secret Stripping & Redaction:** `internal/runner/adapter_common.go` unconditionally strips `SHARK_INLINE_ATTESTATION_KEY*` from worker environments; `routing/redact.go`, `runner/redact.go`, `workercontrol/envelope.go`, and `gateresult/text.go` scrub/reject auth headers, API keys, JWTs, and prompt leaks.
- **Cryptographic Inline Receipts:** `internal/inlineattest/` uses parent-only Ed25519 signing, `0600` `O_NOFOLLOW` PEM key loading, and `subtle.ConstantTimeCompare` on 32-byte single-use launch token SHA-256 digests under dual `flock`.

---

## Related Documents

- [Security Patterns](../analysis/security-patterns.md)
- [Technical Debt Summary](summary.md)
- [Remediation Plan](remediation-plan.md)
- [API Reference](../reference/api-reference.md)
