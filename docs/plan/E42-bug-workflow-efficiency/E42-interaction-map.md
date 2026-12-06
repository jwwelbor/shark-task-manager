# E42 Cross-Feature Interaction Map

**Epic**: [E42 Bug workflow efficiency](./epic.md)
**Shape source**: [architecture.md §4 Integration approach](./architecture.md#4-integration-approach)

| ID | Producer feature | Consumer feature(s) | Shape | Payload | Style |
|----|------------------|---------------------|-------|---------|-------|
| I-01 | E42-F01 Deterministic checks before review | E42-F02 Stop rework that makes no progress | architecture.md §4, deterministic-check evidence consumed by derived blocker-set decision | Check identity, baseline and candidate/tree identity, changed paths, outcome, bounded output | Persisted gate evidence exposed through Shark CLI; shared contract test: `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract` |
