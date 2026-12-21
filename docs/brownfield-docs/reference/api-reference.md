# API Reference

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:46:00-06:00

Shark exposes **two external control planes**:
1. **HTTP REST & Viewer JSON API** (`cmd/server` on `127.0.0.1:8080` or `$PORT`; `shark web` on `127.0.0.1:7777–7790`), mounted on a Go 1.22+ `http.ServeMux` wrapped with `otelhttp.NewHandler(mux, "shark-api")` (`internal/viewer/server/server.go:103-147`).
2. **CLI JSON / Field Contract** (`shark ... --json [--field <expr>]`), documented in Section 4 below.

---

## Global HTTP Characteristics

- **Authentication / Authorization:** **None** on any endpoint. Only `GET /api/v1/questions/{key}/full` checks an unauthenticated `?actor=` query parameter against service-level responder/owner permissions (`403` on denial).
- **CORS (`internal/api/viewer/cors.go`):** `WithLocalCORS` is applied **only** to `/api/v1/viewer/*` and `/api/v1/edit/file` (whitelists `Origin` hostname `localhost` or `127.0.0.1` on any port). `/api/v1/{epics,features,tasks,questions}` have **no CORS middleware**.
- **Request Body Limits:** Viewer mutations and `PUT /api/v1/edit/file` cap JSON request bodies at **2 MiB** (`413 Request Entity Too Large`). Core `/api/v1/{epics,features,tasks}` handlers do not enforce a body-size cap.
- **Rate Limiting:** None.
- **Standard Error Envelope (`internal/api/common.go:18-22`):**
  ```json
  {
    "error": "Bad Request",
    "message": "human-readable error detail",
    "details": ["optional validation details"]
  }
  ```
  Viewer tag queries may include `"unregistered_tags": [...]` (`internal/api/viewer/handler.go:604`).

---

## 1. System & SPA Endpoints (`internal/viewer/server/server.go`)

| Method | Path | Purpose | Response | Status Codes |
|---|---|---|---|---|
| `GET` | `/{$}` | Serves embedded 8,841-line single-file SPA (`internal/viewer/assets/viewer.html`) | `text/html; charset=utf-8` | `200` |
| `GET` | `/health` | Database connectivity health probe (`repoDB.PingContext`) | `text/plain` `"OK"` | `200`, `503` |

---

## 2. Core REST Entity Endpoints (`internal/api/`)

> **Coverage Gap:** Only **Epics**, **Features**, **Tasks**, and **Questions** are exposed on `/api/v1/`. **Bugs**, **Change-Cards**, **Tech-Debt**, **Ideas**, and **Sprints** have no REST CRUD endpoints despite services existing in `ServiceContainer`.

### 2.1 Epics (`internal/api/epic_handler.go:47-53`)

| Method | Path | Query / JSON Body | Success Response | Error Codes |
|---|---|---|---|---|
| `GET` | `/api/v1/epics` | `?status=` | `200` `[]*models.Epic` | `500` |
| `POST` | `/api/v1/epics` | `{title*, description, status, priority, business_value}` | `201` + `Location` + `*models.Epic` | `400`, `500` |
| `GET` | `/api/v1/epics/{key}` | — | `200` `*models.Epic` | `404`, `500` |
| `PATCH` | `/api/v1/epics/{key}` | `{title, description}` | `200` `*models.Epic` | `400`, `404`, `500` |
| `DELETE` | `/api/v1/epics/{key}` | — | `204` *(empty)* | `404`, `500` |
| `GET` | `/api/v1/epics/{key}/next-status` | — | `200` `*services.NextStatusInfo` | `404`, `500` |
| `POST` | `/api/v1/epics/{key}/transition` | `TransitionStatusRequest` (`target_status*`, `force`, `reason`, `agent`, `session_id`, `from_status`, `outcome`, `force_repeat`, `guard_advance`) | `200` `*services.TransitionResult` | `400`, `404`, `422`, `500` |

### 2.2 Features (`internal/api/feature_handler.go:47-53`)

| Method | Path | Query / JSON Body | Success Response | Error Codes |
|---|---|---|---|---|
| `GET` | `/api/v1/features` | `?epic=&status=` | `200` `[]*models.Feature` | `500` |
| `POST` | `/api/v1/features` | `{epic_key*, title*, description, status, execution_order}` | `201` + `Location` + `*models.Feature` | `400`, `404`, `500` |
| `GET` | `/api/v1/features/{key}` | — | `200` `*models.Feature` | `404`, `500` |
| `PATCH` | `/api/v1/features/{key}` | `{title, description, execution_order}` | `200` `*models.Feature` | `400`, `404`, `500` |
| `DELETE` | `/api/v1/features/{key}` | — | `204` *(empty)* | `404`, `500` |
| `GET` | `/api/v1/features/{key}/next-status` | — | `200` `*services.NextStatusInfo` | `404`, `500` |
| `POST` | `/api/v1/features/{key}/transition` | `TransitionStatusRequest` | `200` `*services.TransitionResult` | `400`, `404`, `422`, `500` |

### 2.3 Tasks (`internal/api/task_handler.go:50-56`)

| Method | Path | Query / JSON Body | Success Response | Error Codes |
|---|---|---|---|---|
| `GET` | `/api/v1/tasks` | `?epic=&feature=&status=&agent=&title_search=&show_all=&blocked=&limit=&offset=` | `200` `[]*models.Task` | `500` |
| `POST` | `/api/v1/tasks` | `{epic_key*, feature_key*, title*, agent_type, priority, execution_order, depends_on, description}` | `201` + `Location` + `*models.Task` | `400`, `404`, `500` |
| `GET` | `/api/v1/tasks/{key}` | — | `200` `*models.Task` | `404`, `500` |
| `PATCH` | `/api/v1/tasks/{key}` | `{title, description, priority, agent_type, execution_order}` | `200` `*models.Task` | `400`, `404`, `500` |
| `DELETE` | `/api/v1/tasks/{key}` | — | `204` *(empty)* | `404`, `500` |
| `GET` | `/api/v1/tasks/{key}/next-status` | — | `200` `*services.NextStatusInfo` | `404`, `500` |
| `POST` | `/api/v1/tasks/{key}/transition` | `TransitionStatusRequest` | `200` `*services.TransitionResult` | `400`, `404`, `409` (dependency hold), `422`, `500` |

### 2.4 Questions (`internal/api/question_handler.go:57-71`)
*All Question endpoints enforce strict query-param allowlisting, `DisallowUnknownFields()`, and trailing-JSON rejection.*

| Method | Path | Query / JSON Body | Success Response | Error Codes |
|---|---|---|---|---|
| `GET` | `/api/v1/questions` | `?status=&requester=&blocking=&limit=&offset=` | `200` `[]models.QuestionProjection` | `400`, `500` |
| `POST` | `/api/v1/questions` | `{title*, summary*, requester*, description, blocking}` | `201` + `Location` + `QuestionProjection` | `400`, `409`, `500` |
| `GET` | `/api/v1/questions/open-by-responder` | `?responder=*&limit=&offset=` (limit 1–100, default 50) | `200` `[]models.QuestionProjection` | `400`, `500` |
| `GET` | `/api/v1/questions/blocking-for` | `?entity_key=*&limit=&offset=` | `200` `[]*services.QuestionBlock` | `400`, `404`, `500` |
| `GET` | `/api/v1/questions/{key}/full` | `?actor=*` | `200` `*models.QuestionFullProjection` | `400`, `403`, `404`, `500` |
| `GET` | `/api/v1/questions/{key}` | — | `200` `QuestionProjection` | `404`, `500` |
| `PATCH` | `/api/v1/questions/{key}` | `{title, summary, requester, description, blocking}` (`status` forbidden) | `200` `QuestionProjection` | `400`, `404`, `409`, `500` |
| `DELETE` | `/api/v1/questions/{key}` | — | `204` *(empty)* | `404`, `409`, `500` |
| `GET` | `/api/v1/questions/{key}/next-status` | — | `200` `*services.NextStatusInfo` | `404`, `500` |
| `POST` | `/api/v1/questions/{key}/transition` | `TransitionStatusRequest` | `200` `*services.TransitionResult` | `400`, `404`, `409`, `422`, `500` |
| `POST` | `/api/v1/questions/{key}/workflow` | `{resolution_owner*, responders*[]}` | `200` `QuestionProjection` | `400`, `404`, `409`, `500` |
| `POST` | `/api/v1/questions/{key}/response` | `{session*, responder*, summary*, evidence_pointer*}` | `200` `QuestionProjection` | `400`, `404`, `409`, `500` |
| `POST` | `/api/v1/questions/{key}/resolve` | `{owner*, resolution_kind*, resolution_pointer}` | `200` `QuestionProjection` | `400`, `404`, `409`, `500` |
| `POST` | `/api/v1/questions/{key}/withdraw` | `{owner*, reason*}` | `200` `QuestionProjection` | `400`, `404`, `409`, `500` |
| `POST` | `/api/v1/questions/{key}/supersede` | `{owner*, reason*, superseded_by*}` | `200` `QuestionProjection` | `400`, `404`, `409`, `500` |

---

## 3. Viewer Read, Mutation & File-Edit Endpoints (`internal/api/viewer/`)

*All endpoints below are wrapped in `WithLocalCORS`.*

### 3.1 Viewer Read Endpoints (`internal/api/viewer/handler.go`)

| Method | Path | Query Parameters | Response | Error Codes |
|---|---|---|---|---|
| `GET` | `/api/v1/viewer/summary` | — | `200` entity counts, status colors & phases | `500` |
| `GET` | `/api/v1/viewer/hierarchy` | `?tag=` (repeatable), `?include_terminal=true` | `200` epic/feature/task tree + standalone entity lists | `400` (`unregistered_tags`), `500` |
| `GET` | `/api/v1/viewer/history/{key}` | — | `200` entity status history trail | `400`, `404`, `500` |
| `GET` | `/api/v1/viewer/file/{key...}` | Entity key OR project-relative path (containing `/` or `.`) | `200` `services.FileResponse` (markdown content) | `400`, `403` (root escape), `404`, `413` (>2 MiB), `500` |
| `GET` | `/api/v1/viewer/features/{key}/tasks` | `?status=&agent=&blocked=true\|false&limit=&offset=&tag=` (limit 1–500, def 200) | `200` task list with relationships | `400`, `404`, `500` |
| `GET` | `/api/v1/viewer/recent-activity` | `?entity_type=&limit=&since=` (RFC3339; limit 1–200, def 50) | `200` recent activity events | `400`, `500` |
| `GET` | `/api/v1/viewer/workflow-meta` | — | `200` workflow definitions, phases & color palette | `500` |
| `GET` | `/api/v1/viewer/nav-folders` | — | `200` configured `web.browsable_folders` | `500` |
| `GET` | `/api/v1/viewer/folder-files/{path...}` | Non-empty relative path | `200` directory file listing | `400`, `403` (root escape), `500` |
| `GET` | `/api/v1/viewer/notes/{key}` | — | `200` entity notes | `400`, `404`, `500` |
| `GET` | `/api/v1/viewer/related-docs/{key}` | — | `200` related documents | `400`, `404`, `500` |
| `GET` | `/api/v1/viewer/tags` | — | `200` managed tag vocabulary | `500` |
| `GET` | `/api/v1/viewer/sprint/overview` | `?key=S###` (optional) | `200` sprint overview | `400`, `404`, `500` |
| `GET` | `/api/v1/viewer/sprint/plan` | `?key=S###` (optional) | `200` sprint planning bundle | `400`, `404`, `500` |
| `GET` | `/api/v1/viewer/sprint/report` | `?key=S###` (optional) | `200` sprint analytics report | `400`, `404`, `500` |

### 3.2 Viewer Mutation & File-Edit Endpoints (`mutation_handler.go`, `edit_handler.go`)

| Method | Path | Request Body (Strict JSON, max 2 MiB) | Response | Error Codes |
|---|---|---|---|---|
| `PATCH` | `/api/v1/viewer/epics/{key}` | `{title, description, priority, business_value, size, clear_size}` | `200` updated `*models.Epic` | `400`, `404`, `409`, `413`, `500` |
| `PATCH` | `/api/v1/viewer/features/{key}` | `{title, description, execution_order, size, clear_size}` | `200` updated `*models.Feature` | `400`, `404`, `409`, `413`, `500` |
| `PATCH` | `/api/v1/viewer/tasks/{key}` | `{title, description, priority, agent_type, execution_order, size, clear_size}` | `200` updated `*models.Task` | `400`, `404`, `409`, `413`, `500` |
| `POST` | `/api/v1/viewer/epics\|features\|tasks/{key}/transition` | `{target_status*, force, reason, agent}` | `200` `*services.TransitionResult` | `400`, `404`, `409`, `413`, `422`, `500` |
| `POST` | `/api/v1/viewer/epics\|features\|tasks/{key}/notes` | `{note_type*, content*, created_by}` | `201` `*models.EntityNote` | `400`, `404`, `409`, `413`, `500` |
| `POST` | `/api/v1/viewer/epics\|features\|tasks\|questions/{key}/relationships` | `{relationship_type*, to_key*}` | `201` `*models.EntityRelationship` | `400`, `404`, `409`, `413`, `500` |
| `DELETE` | `/api/v1/viewer/epics\|features\|tasks\|questions/{key}/relationships/{relationship_type}/{to_key}` | *(path params)* | `204` *(empty)* | `400`, `404`, `409`, `500` |
| `PUT` | `/api/v1/edit/file` | `{path*, content*}` | `200` `{path, bytes_written}` | `400`, `403` (root escape), `413`, `500` |
| `OPTIONS` | `/api/v1/viewer/*` & `/api/v1/edit/file` | CORS preflight | `204` | — |

---

## 4. Machine-Readable CLI Surface (`cmd/shark`)

The primary agent/automation interface is the `shark` CLI (`43` registered top-level commands, `205` Cobra commands) using global flags `--json` (or `SHARK_OUTPUT=json`) and `--field <dot.path>`:

| Command Group | Key Commands | Purpose |
|---|---|---|
| **Dispatch & Planning** | `shark next <key> --json`, `shark plan [root\|sprint\|bugs\|change-cards\|tech-debt]`, `shark run <key>` | Keyed workflow dispatch & prompt assembly, read-only selection, autonomous runner |
| **Leases** | `shark claim`, `shark heartbeat`, `shark release`, `shark claims` | Work-lease acquisition, keepalive, release |
| **Inspect (`inspect`)** | `list`, `get`, `view`, `search`, `recent`, `skill`, `agent`, `data`, `routing` | Entity/spec inspection, FTS5 search, embedded bundle access, routing diagnostics |
| **Manage (`manage`)** | `create`, `update`, `delete`, `status` (`set`/`advance`/`transitions`/`history`/`resume`), `notes`, `context`, `related-docs`, `history` | Polymorphic CRUD, transitions, notes, context JSON, document linking |
| **Entity & Admin (`advanced`)** | `epic`, `feature`, `task`, `bug`, `change`, `td`, `idea`, `question`, `sprint`, `analytics`, `progress`, `admin` (`init`, `validate`, `config`, `cloud`, `migrate`, `workflow`, `overrides`, `install-shark-data`, `upgrade`, `validate-data`, `harness`) | Entity-specific operations, sprint management, bundle/DB/workflow administration |
| **Exit Codes** | `0` = OK · `1` = General/Not-Found/Validation · `2` = DB/System Failure · `3` = State Conflict/Business Rule · `4` = `--field` Not Found | Enforced in `cmd/shark/main.go:handleExecuteError` |

---

## Related Documents

- [Interfaces](interfaces.md)
- [Data Models](data-models.md)
- [Security Vulnerabilities](../technical-debt/security-vulnerabilities.md)
- [Request Flow Diagram](../diagrams/data-flow/request-flow.md)
