---
feature_key: E44-F04
epic_key: E44
title: sharkdata Bundle Modularization & Runner Cleanup
order: 4
size: 3
description: Split internal/sharkdata/embed.go (1,553 LOC) into cohesive validator files, share bounds constants across workercontrol/gateresult, plan deprecation of legacy runner text outcome parsing, and track runner/workflow follow-ups B127 and B128.
---

# sharkdata Bundle Modularization & Runner Cleanup

Split `internal/sharkdata/embed.go` (1,553 LOC) into cohesive validator files, extract shared bounds constants across `workercontrol` and `gateresult`, plan deprecation of legacy runner text outcome parsing alongside `gate_result_v1`, and track `B127` (`CodexDispatcher` `--full-auto` flag on `codex-cli 0.178.0+`) and `B128` (`feature.yaml` `draft` rework route) linked to `E44`. This feature removes the remaining non-persistence monolith in `internal/sharkdata/` and hardens runner compatibility while preserving `make test-bench` contracts (`X-07`–`X-14`). Execution order: 4 (sequenced after `E44-F03`; no direct `X-15` persistence-layer consumption).

- **Epic PRD**: [epic.md](../epic.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
