# B115 auto-unblock repair evidence

Current proposal is [revision 5](B115-auto-unblock.repair-plan-r5.md), pending independent review. Its SHA-256 is `959089f02313fca579373a727bc9f14ab739c8606ce48913bd4bd63adfa821d6`. Earlier plans and their findings remain available in [revision 4](B115-auto-unblock.repair-plan-r4.md) and [review 4](B115.auto-unblock-plan-review-r4.md), [revision 3](B115-auto-unblock.repair-plan-r3.md) and [review 3](B115.auto-unblock-plan-review-r3.md), [revision 2](B115-auto-unblock.repair-plan-r2.md) and [review 2](B115.auto-unblock-plan-review-r2.md), and [revision 1](B115-auto-unblock.repair-plan.md) and [review 1](B115.auto-unblock-plan-review-r1.md). Record candidate identities, commands, results, review and QA here. After approval, preserve the plan bytes and use the parent-supplied path, digest and baseline.

Planning lookup: `shark related-docs list B115 --json` returned the B115 research report; E10-F06 returned an empty list; B101 returned its research, plan, evidence and plan review. Explicit references were read, including E10-F06, B101 and B114. The existing same-named file-publication B115 plan belongs to a different bug and is not evidence for this repair. Branch merge base and `origin/main` both resolved to `55761d4d0a2384a6d116dab7e7b398b1c013c64b`; branch diff contains only B113/B115 research documents. No test or approval has been claimed at this stage.

## O1
Pending development, review and QA.

## O2
Pending development, review and QA.

## O3
Pending development, review and QA.

## O4
Pending development, review and QA.

## O5
Pending development, review and QA.

## O6
Pending development, review and QA.

## O7
Pending development, review and QA. F16 and F17 specify the required indexing and recovery evidence.

## Revision 2 planning

The revision 1 review found four planning blockers: cross-feature aggregate coherency, mixed-epic recovery, production transition result preservation, and bounded edited-file decomposition. Revision 2 specifies each response; independent plan review remains pending. Existing research and baseline are reused, with baseline and origin/main both verified as `55761d4d0a2384a6d116dab7e7b398b1c013c64b` during this revision. B114 review 2 in its owning checkout was read; WWGM B115 bug and research concern unrelated file publication. No candidate, tests, approval, or QA is claimed. Historical mixed-epic blocks and relationship changes after blocking remain a documented limitation.

## Revision 3 planning

Review 2 findings F5–F9 remain recorded in the linked review. Revision 3 proposes explicit batch completion recovery, ancestor trigger provenance, persisted-source concurrency protection, metadata-only preservation, and empty-policy/alias handling. These are planning dispositions only: independent review must evaluate them; development, test, review and QA evidence remain pending. B114 related document 944 independently approved its separate formatter plan, not delivered at this baseline. Its approved neutral label must be reconciled if integrated before this candidate; the current baseline is retained. No production code was changed.

## Revision 4 planning disposition — 2026-12-02

[Revision 4](B115-auto-unblock.repair-plan-r4.md) carries review 3 F10–F15 as explicit planned assertions and changes, not passed tests. The original diagnosis and baseline are reused. B040's delivered fail-closed scan requirement is added to O3; B105 review 833, B117 review 3, and B114 review 3 were read in their owning worktrees. B105 and B117 proposals remain unapproved and do not alter B115's authority. The declared baseline and local merge base and origin/main all resolve to `55761d4d0a2384a6d116dab7e7b398b1c013c64b`. Independent review, implementation, tests and QA remain pending. No new owner disposition is claimed.

## Revision 5 planning disposition

Review 4 returned the previous plan to repair planning. The [research and production-path reproduction](B115.research-report.md) and the prior findings remain applicable. The original baseline `55761d4d0a2384a6d116dab7e7b398b1c013c64b` resolves as a full commit and is the branch merge base with local `origin/main`, now `6e131f811f283b7dba8f9f85556f1c075f8ceb64`. The pinned diff contains only planning, research and review documents. Independent review must confirm the baseline and this revision's committed digest before approval. Implementation, tests, code review and QA are pending.

- **F16, Shark finding 6594.** Plan preserves same-target aggregate maintenance and root refresh, with zero lifecycle writes. Ordinary and guarded transitions retain their result and warning after a post-commit indexing error. Fault controls check committed state through a second reader and zero indexing on rollback. This applies B117 C08 to the changed boundaries.
- **F17, Shark finding 6595.** Plan refreshes each actually changed searchable task and status-changed aggregate after commit. The real FTS checks distinguish block and recovery through both producers. The fault case checks later refreshes and the existing repository rebuild.
- **F18, Shark finding 6596.** Plan requires an eligible manual intermediary with no alternate path to its active descendant. The assertion pins the intermediary's unchanged hold, the descendant's new hold and the lack of release on root completion.
- **F19, Shark finding 6597.** Plan pins the populated and cleared task projection of both HTTP PATCH routes. The shared producer checks also carry B050's delivered omitted/set behavior, TD-066's atomic clear and E07-F42's size behavior.

The parent-project related-document lookup returned the research, earlier plans, reviews and this evidence record. E10-F06's empty list was followed by reading its committed feature file. Relevant source and approval checks included B101 and B096's independent reviews, B040's original M1/M3 and delivered fix, B047's transaction invariant, E21-F03's approved ADR, and E07-F43's delivered indexing requirements. B114 revision 3 approval (document 944), B105 review (document 833), and B117 revision 6 approval (document 979, TechLead note 6548) were checked in their owning worktrees. B117's task-service and indexing-helper source matches on both declared baselines. B105's unresolved approval concerns its separate completion-gate redesign. B048's research was read from its owning commit `bfd879d1`. The delivered B050 and TD-066 records carry its applicable behavior.

The WWGM B110 accepted decision and archived successor review concern paid capture. The WWGM B115 research, Architect decision note 3642 and project archive of independent review 779 concern file publication. These sources establish neither a dependency policy nor an exception for this repair. The CC-044 owner decisions govern committing the plan and retaining the approved snapshot. No applicable authority conflict requires an owner disposition.

The viewer count contract was checked against E27-F02 REQ-F-001 and REQ-F-002 and the baseline `CountBlocked`/`CountsByFeature` queries. Automatic block and release must change the counts with the marker. The count definition and explicit override behavior are preserved.
