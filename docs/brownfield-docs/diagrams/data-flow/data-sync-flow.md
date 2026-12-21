# Data & Synchronization Flow

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:54:00-06:00

Shark synchronizes and projects data across **five distinct persistence planes**: SQLite/Turso relational tables, FTS5 search index (`entity_search_fts`), project Markdown spec files (`docs/plan/`), embedded + disk `shark-data/` templates/workflows, and `.shark/` runtime attempt/inventory journals.

```mermaid
flowchart LR
    subgraph ContentBundle["3-Tier Content Resolution"]
        OVR["1. shark-data/overrides/<path><br/>(Full local replacement)"]
        DISK["2. shark-data/<path><br/>(Materialized bundle)"]
        EMB["3. internal/sharkdata<br/>(//go:embed default_data/)"]
    end

    subgraph PrimaryStore["Relational Store (SQLite WAL or Turso)"]
        TABLES["25 Core Tables<br/>(epics, features, tasks, bugs, sprints,<br/>questions, entity_notes, entity_history...)"]
        VIEWS["9 SQL Views<br/>(*_display_data JSON views,<br/>viewer_task_relationships, *_documents)"]
        FTS["entity_search_fts<br/>(FTS5 porter unicode61)"]
    end

    subgraph Filesystem["Project & Runtime Filesystem"]
        SPECS["docs/plan/**/*.md<br/>(Specs & frontmatter)"]
        BACKUPS[".shark-backups/<db>/<date>/<br/>(Daily DB+WAL+SHM snapshots)"]
        RUNS[".shark/runs/<run_id>/<br/>(attempts/*.json, .prompt, run.log, transcripts)"]
        INV[".shark/harness-inventory.json<br/>(Atomic 0600 probe cache)"]
        LOGS["./shark.log &<br/>shark-data/.stats/events.jsonl"]
    end

    subgraph BackupTools["Cross-Backend Utilities"]
        DUMP["cmd/dbdump & cmd/dbrestore"]
    end

    OVR -->|"precedence 1"| TMPL["OrchestratorRenderer &<br/>Workflow/Research Loaders"]
    DISK -->|"precedence 2"| TMPL
    EMB -->|"precedence 3"| TMPL

    TABLES -->|"SQL Views"| VIEWS
    TABLES -->|"Post-commit SearchIndexer /<br/>RebuildSQL (8 entity types)"| FTS
    TABLES <-->|"EntityFileWriter /<br/>EditService (PUT /api/v1/edit/file) /<br/>shark sync"| SPECS
    TABLES -->|"ensureLocalBackup (1x/day, keep 7)"| BACKUPS
    TABLES <-->|"Turso <-> Local SQLite"| DUMP

    RUNNER["RunController & GatePersist"] -->|"Dual flock atomic JSON/0600"| RUNS
    RUNNER -->|"Single SQL TX"| TABLES
    PROBER["ExecHarnessProber"] -->|"Atomic 0600"| INV
    OBS["internal/observability"] -->|"Append-only (no rotation)"| LOGS
```
