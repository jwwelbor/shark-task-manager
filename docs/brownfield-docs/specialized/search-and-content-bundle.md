# Specialized Subsystems: Search Index, Embedded Content Bundle & Multi-Harness AI Integrations

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:08:00-06:00

*(Note: Shark does not use message queues, Redis/in-memory distributed caches, ML training pipelines, or Kubernetes orchestration; those categories are intentionally omitted. The three domain-specific technical subsystems below are unique to Shark.)*

---

## 1. Full-Text Search Subsystem (`internal/searchindex/`, `internal/repository/search/`)

- **Engine:** SQLite **FTS5** virtual table `entity_search_fts` with `tokenize='porter unicode61'` (`internal/searchindex/sql.go:18`), introduced in schema v24 and expanded in v30.
- **Indexed Columns:** `entity_type UNINDEXED`, `entity_id UNINDEXED`, `key`, `title`, `body`, `note_text`, `metadata_text`, `status UNINDEXED`, `severity UNINDEXED`.
- **Entity Coverage (8 types):** `epic`, `feature`, `task`, `bug`, `change`, `tech_debt`, `idea`, `question` (explicitly excluding `Question.ContextData` so private responder state is never leaked in search results).
- **Update & Query Patterns:**
  - Incremental post-commit indexing via `SearchIndexer.IndexEntity` callbacks (`internal/services/typed_transition_tx.go`, `internal/gatepersist/coordinator.go`).
  - Full rebuild via `searchindex.RebuildSQL()` during schema upgrades.
  - Safe query construction (`internal/repository/search/repository.go:buildFTSQuery`): splits whitespace tokens, escapes internal `"` → `""`, wraps each token in `"..."`, and binds as `?` in `MATCH ?`.

---

## 2. Embedded `shark-data` Content Bundle (`internal/sharkdata/`, `internal/templates/`)

Shark ships its default workflows, specialist personas, skills, prompt templates, and research recipes directly inside the binary using `//go:embed all:default_data` (`internal/sharkdata/embed.go`).

### Bundle Structure (`internal/sharkdata/default_data/`)
- **`manifest.yaml`:** Declares canonical namespaces (`bug`, `change`, `epic`, `feature`, `sprint`, `task`, `tech_debt`, `_shared`, `_partials`), `shared_prompt_allowlist`, and 24 canonical skills.
- **`workflow/` (8 YAML files):** Per-entity route-based workflows (`epic`, `feature`, `task`, `bug`, `change`, `tech-debt`, `sprint`, `question`).
- **`agents/` (14 `.md` files):** Specialist persona prompts inlined by `dispatch_prompt.go` on `shark next <key> --json`.
- **`skills/` (24 skill directories):** Bundled workflow/craft skills (`SKILL.md`, `context/`, `workflows/`, `references/`) retrieved by host coordinators via `shark skill get <name>`.
- **`prompts/` & `file_templates/` (5 templates):** Entity markdown templates and step prompt templates supporting `{{include: ...}}` and `{{augment: ...}}`.
- **`research/recipes.yaml`:** Research validation recipes loaded by `internal/research/`.

### 3-Tier Precedence & 5-State Override Drift Tracking
1. `<dataRoot>/overrides/<path>` — full file replacement (never merged; preserved across `shark admin upgrade`).
2. `<dataRoot>/<path>` — materialized on-disk bundle (`shark admin install-shark-data` / `upgrade`).
3. `sharkdata.ReadEmbedded(<path>)` — compiled-in zero-config backstop.

`OverrideStatusAt` (`internal/sharkdata/overrides_status.go`) compares local overrides against `.shark-override-baselines.json` (schema v1) to classify every regular file as `current`, `upstream_changed`, `identical_redundant`, `orphaned`, or `baseline_unknown` (symlinks are never opened).

---

## 3. Third-Party AI Harness Integrations (`internal/runner/`, `internal/routing/`)

Shark integrates with three external AI coding CLI harnesses via direct `os/exec` subprocess invocation (zero HTTP LLM SDKs in Go):

| Harness | Dispatcher File | Invocation Mode | Output Decoding | Sandbox / Tool Controls |
|---|---|---|---|---|
| **Claude Code (`claude`)** | `internal/runner/claude_dispatcher.go` | `claude -p <prompt> --output-format json\|text` | Single JSON result envelope (`session_id`, `modelUsage`, `usage`, `total_cost_usd`) | `--allowedTools`, `--disallowedTools` (always enforces `DefaultDisallowedTools`; `read-only` blocks `Edit`/`Write`/`NotebookEdit`) |
| **OpenAI Codex (`codex`)** | `internal/runner/codex_dispatcher.go`, `routing/inventory/prober.go` | `codex exec --json --skip-git-repo-check` + `codex app-server --stdio` (JSON-RPC 2.0 catalog probe) | JSONL stream (`turn.started`, `agent_message`, `turn.completed`) + `$CODEX_HOME/sessions/*.jsonl` | `-c sandbox_mode=workspace-write\|read-only`, `-c approval_policy="never"`, `-c model_reasoning_effort=...` |
| **GitHub Copilot (`copilot`)** | `internal/runner/copilot_dispatcher.go` | `copilot --output-format json --stream off --disallow-temp-dir --no-custom-instructions --no-ask-user --disable-builtin-mcps -p <prompt>` | JSONL stream (`session.start`, `model.call_start`, `assistant.message`, `session.usage_checkpoint`, `result`) | Translates `Bash(...)` → `shell(...)` via `--allow-tool`/`--deny-tool`; never passes `--allow-all-tools` |

- **Benchmark Corpus (`bench/` & `tests/contracts/`):** 651 files under `bench/` plus 103 contract test files (`-tags=benchcontracts`) support E40/E41 deterministic replay and multi-harness routing comparison using SHA-256-verified `FrozenPlanBundle` plans.

---

## Related Documents

- [System Components](../architecture/components.md)
- [Workflows](../behavior/workflows.md)
- [Data & Synchronization Flow](../diagrams/data-flow/data-sync-flow.md)
