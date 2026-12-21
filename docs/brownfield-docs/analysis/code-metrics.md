# Code Metrics

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:02:00-06:00

All figures below were measured directly from the repository at commit `c2099442` (`2026-12-20`) using `go list -json ./...`, Go AST parsing, and a clean workspace scan excluding `.git`, `.claude`, `.worktrees`, `.shark-run-worktrees`, `dev-artifacts`, `graphify-out`, `bin`, `tmp`, and `.shark`.

---

## 1. Repository-Wide Lines of Code by Language

| Language | Files | Total LOC | Share of Code LOC (excl. Markdown) |
|---|---:|---:|---:|
| **Go (all active dirs)** | 1,800 | 501,239 | 77.9% |
| — Go Production (`./...` module) | 689 | 156,059 | 24.3% |
| — Go Tests (`./...` module) | 1,065 | 333,951 | 51.9% |
| — Go Outside Main Module (`bench/`, etc.) | 46 | 11,229 | 1.7% |
| **Shell (`.sh`)** | 180 | 81,277 | 12.6% |
| **JSON** | 414 | 31,293 | 4.9% |
| **Python** | 87 | 19,764 | 3.1% |
| **HTML** (`viewer.html` = 8,841 LOC) | 2 | 9,563 | 1.5% |
| **YAML** | 104 | 7,412 | 1.2% |
| **PowerShell / TOML / SQL / JS** | 8 | 900 | 0.1% |
| **Markdown** (specs, guides, skills, agents) | 6,129 | 1,002,651 | *(documentation)* |

---

## 2. Go Module Structural Metrics (`go list -json ./...`)

| Metric | Value | Benchmark / Gate |
|---|---:|---|
| Total Go packages | **93** | — |
| Production `.go` files | **689** | — |
| Test `*_test.go` files | **1,065** | — |
| Production LOC | **156,059** | — |
| Test LOC | **333,951** | — |
| **Test-to-production LOC ratio** | **2.14x** | Strong (industry typical: 0.8x–1.5x) |
| **Test-to-production file ratio** | **1.55x** | Strong |
| Average production file size | **226.5 LOC** | Under 500-LOC ceiling (`scripts/check_file_length.go`) |
| Production files > 500 LOC | **32** (4.6% of files) | Grandfathered legacy ceiling violations |
| Production files > 1,000 LOC | **8** (1.2% of files) | Primary decomposition targets |
| Total production functions | **5,849** | — |
| Exported interfaces | **230** | Heavy consumer-side interface segregation |
| Domain model structs (`internal/models`) | **49** | Zero internal deps (`fan-in = 44`) |

---

## 3. Top 20 Packages by Production LOC & Test Ratio

| Package | Prod Files | Prod LOC | Test Files | Test LOC | Test/Prod Ratio | Fan-In | Fan-Out |
|---|---:|---:|---:|---:|---:|---:|---:|
| `internal/cli/commands` | 160 | 38,024 | 265 | 77,399 | 2.04x | 1 | 35 |
| `internal/services` | 123 | 32,140 | 128 | 70,735 | 2.20x | 10 | 32 |
| `internal/runner` | 59 | 13,294 | 129 | 28,437 | 2.14x | 3 | 16 |
| `internal/db` | 10 | 8,249 | 22 | 9,034 | 1.10x | 8 | 2 |
| `internal/routing` | 22 | 5,447 | 17 | 4,000 | 0.73x | 4 | 1 |
| `internal/repository/task` | 19 | 4,301 | 17 | 4,295 | 1.00x | 2 | 7 |
| `internal/config/workflow` | 17 | 4,240 | 29 | 8,578 | 2.02x | 4 | 5 |
| `internal/cli` | 18 | 3,177 | 18 | 4,460 | 1.40x | 3 | 23 |
| `internal/models` | 27 | 2,922 | 18 | 4,738 | 1.62x | 44 | 0 |
| `internal/sharkdata` | 4 | 2,271 | 13 | 4,109 | 1.81x | 5 | 0 |
| `internal/gatepersist` | 8 | 2,064 | 15 | 3,060 | 1.48x | 3 | 6 |
| `internal/status` | 10 | 2,013 | 8 | 5,199 | 2.58x | 3 | 4 |
| `internal/repository/sprint` | 8 | 1,967 | 2 | 4,103 | 2.09x | 4 | 4 |
| `internal/repository/feature` | 8 | 1,700 | 1 | 1,038 | 0.61x | 1 | 5 |
| `internal/api/viewer` | 8 | 1,636 | 7 | 4,265 | 2.61x | 1 | 5 |
| `internal/config` | 6 | 1,570 | 21 | 6,900 | 4.39x | 17 | 6 |
| `internal/patterns` | 8 | 1,510 | 8 | 2,869 | 1.90x | 4 | 0 |
| `internal/config/action` | 6 | 1,457 | 4 | 1,274 | 0.87x | 5 | 3 |
| `internal/api` | 5 | 1,398 | 7 | 1,729 | 1.24x | 2 | 4 |
| `internal/templates` | 6 | 1,390 | 22 | 5,603 | 4.03x | 7 | 2 |

### Packages with Zero Co-Located Test Files

| Package | Prod Files | Prod LOC | Notes |
|---|---:|---:|---|
| `internal/repository/worksession` | 1 | 615 | Tested indirectly via root `internal/repository/work_session_repository_test.go` |
| `internal/test/researchrig` | 1 | 258 | Test harness fixture package |
| `internal/searchindex` | 1 | 205 | Tested indirectly via `internal/db` / `internal/repository/search` |
| `internal/repository/document` | 1 | 145 | Tested indirectly via root `internal/repository/document_repository_test.go` |
| `internal/progress` | 1 | 101 | Pure calculation helpers; needs direct unit tests |
| `tests/b117witness/cmd/check` | 1 | 62 | Witness CLI helper |
| `internal/config/validation` | 1 | 28 | Validation helpers |
| `internal/api/transitionerror` | 1 | 26 | Error projection helper |

---

## Related Documents

- [Complexity Analysis](complexity-analysis.md)
- [Dependency Analysis](dependency-analysis.md)
- [Program Structure](../reference/program-structure.md)
- [Test Specifications](../migration/test-specifications.md)
