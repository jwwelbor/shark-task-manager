---
feature_key: E42-F04-durable-review-admission-record-for-carry-eligibil
epic_key: E42
title: Durable review admission record for carry eligibility and QA replay
description: Follow-up to E42-F03 (owner decision 2026-12-11 after UAT round 3 and architect consult, dev-artifacts/2026-12-10-e42-run/consult-architect.md). Problem: admission and QA replay rebuild what was true at admission by joining mutable notes and history rows on free-text reasons and tuples; each UAT round found a new counterexample (E42-F03 UAT round 3 findings B3 rest, B4, B5). Scope: at claim-bound apply, write an immutable, digest-bound admission record (entity, run id, operation digest, predecessor admission id, credited unit set, verdict, plan digest); admission compares against the latest admission record; QA replays by reading the record by id instead of reconstructing a cutoff from notes; resume and force commands write unique durable interval markers so free-text reasons stop being join keys. Covers: ambiguous history metadata, force reasons resembling gate reasons, repeated identical resume reasons, same-status operations applied across the QA cutoff. Until this lands, E42-F03 refuses carry (fails closed) in those history shapes.
---

# Durable review admission record for carry eligibility and QA replay

**Feature Key**: E42-F04-durable-review-admission-record-for-carry-eligibil

---

## Epic

- **Epic PRD**: [Epic](../../epic.md)
- **Epic Architecture**: [Architecture](../../architecture.md) _(if available)_

---

## Goal

### Problem
[Describe the user problem or business need in 3-5 sentences. Be specific about who experiences this problem and why it matters.]

### Solution
[Explain how this feature solves the problem. Focus on the "what" not the "how."]

### Impact
[Define expected outcomes with specific, measurable metrics.]

---

## User Stories

### Must-Have Stories

**Story 1**: As a [user persona], I want to [perform an action] so that I can [achieve a benefit].

**Acceptance Criteria**:
- [ ] [Specific testable criterion 1]
- [ ] [Specific testable criterion 2]
- [ ] [Specific testable criterion 3]

---

## Requirements

### Functional Requirements

1. **REQ-F-001**: [Requirement Title]
   - **Description**: [Clear, specific, testable requirement statement]
   - **Priority**: [Must-Have | Should-Have | Could-Have]
   - **Acceptance Criteria**:
     - [ ] [Specific criterion 1]
     - [ ] [Specific criterion 2]

### Non-Functional Requirements

1. **REQ-NF-001**: [Non-functional requirement]
   - **Description**: [Specific target or constraint]
   - **Measurement**: [How it will be measured]

---

## Acceptance Criteria

**Scenario 1: [Primary Use Case]**
- **Given** [initial context/state]
- **When** [user action is performed]
- **Then** [expected outcome]
- **And** [additional outcome]

---

## Out of Scope

1. **[Feature/Capability]**
   - **Why**: [Reasoning]
   - **Future**: [Whether this may be addressed later]

---

## Success Metrics

1. **[Metric Name]**
   - **What**: [What data point is tracked]
   - **Target**: [Specific goal]
   - **Measurement**: [How to measure]

---

*Last Updated*: 2026-12-11
