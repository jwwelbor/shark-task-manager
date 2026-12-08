# E42 Cross-Feature Interaction Map

**Epic**: [E42 Bug workflow efficiency](./epic.md)
**Shape source**: [architecture.md §4 Integration approach](./architecture.md#4-integration-approach)

| ID | Producer feature | Consumer feature(s) | Shape | Payload | Style | Gate mode | Activation owner | Closure key | Review basis |
|----|------------------|---------------------|-------|---------|-------|-----------|-----------------|-------------|--------------|
| I-01 | E42-F01 Deterministic checks before review | E42-F02 Stop rework that makes no progress | architecture.md §4, deterministic-check evidence consumed by derived blocker-set decision | Check identity, baseline and candidate/tree identity, changed paths, outcome, bounded output | Persisted gate evidence exposed through Shark CLI; shared test: `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract` | live | E42-F02 | T-E42-F02-001 | Closed: F01 producer persistence and fresh CLI readback passed; F02 production blocker-set consumer verified stable exact check identity across repeated failures, correction clearance, ordinary fingerprint preservation, and no synthesized check blocker when identity is absent. |
