---
feature_key: E07-F47-audit-prompts-and-skills-then-add-model-class-guid
epic_key: E07
title: Audit prompts and skills, then add model-class guidance where it helps
description: Measure and trim the rendered prompts and bundled skills, and add class-specific guidance only where paired runs show a benefit. Carries over the instruction-level proposal from cancelled epic E41 and the untracked prompt audit plan.
---

# Audit prompts and skills, then add model-class guidance where it helps

Status: draft for owner review, 2026-12-22. No code yet.

## Where this came from

- **The audit** is `dev-artifacts/planning/shark-model-specific-prompt-audit-plan.md`, dated 2026-12-04. That folder is ignored by git and no Shark item tracked it, so it was never started.
- **Prompts per model class** is E41's `model-class-instruction-levels-proposal.md`. It went into the archive when E41 was cancelled.
- **The mechanism already exists.** E34-F01 let prompts branch on harness and model. No shipped prompt, persona or skill uses it.

This spec replaces the first two. The plan's audit template is saved here as [prompt-audit-template.md](prompt-audit-template.md).

## Problem

Every model gets the same prompt. A deep model may be paying for procedure it doesn't need, and a fast model may be missing structure it does need. We have measured neither.

Sizes on 2026-12-22, using bytes divided by four as a rough token count:

| Rendered prompt | About |
|---|---|
| feature task generation | 10,000 tokens |
| feature code review | 9,300 |
| feature test planning | 9,100 |
| bug development | 8,900 |
| bug code review | 8,700 |
| task development | 8,500 |

The bundle has 196 skill files, about 1.46 MB. A first scan of file references found 164 linked from a workflow step, 19 used only by Rider, and 13 (63 KB) that nothing appears to use. "Linked" doesn't mean a worker reads it.

## Approach

### 1. Audit

Cover every rendered prompt, persona and skill file. For each, record:

- **Is it used?** Name the step or Rider action that reads it. If there is none, delete it.
- **What does each group of instructions change?** Mark it keep, merge, candidate for removal, or enforce in code.
- **Is it said elsewhere?** Compare it with the CLI's own rules and the rest of the prompt.

A model calling an instruction redundant makes it a candidate and nothing more. Keep instructions tied to a past failure until a test covers that failure.

The result is one table in this folder and a list of proposed cuts for the owner. Unused files and exact duplicates can go straight away.

### 2. Trim the shared prompt

Start with `task/development` and `feature/code_review`. They are among the largest, and development runs once per task. Trimming helps every model, so it comes before any class-specific text.

### 3. Add class guidance only where it wins

| Class | Starting idea to test |
|---|---|
| `deep` | Goal, constraints, evidence and result format, with less procedure |
| `balanced` | A short procedure, key decisions and common mistakes |
| `fast` | An ordered checklist, explicit if/then and stop rules, one short example |

- One template per step. Class text goes in conditional blocks. There are no copied prompts.
- Acceptance criteria, permissions, evidence, result format, outcomes and stop rules are the same for every class.
- The class comes from the route E07-F46 chose. If the class is unknown, render the shared prompt.

## How we decide

Compare the old and new prompt on the same model, effort, CLI and cases. Use at least these four:

1. a small bug fix
2. a review with a planted defect
3. work whose acceptance criteria changed partway
4. work with missing evidence, where the right answer is to stop

Run each case three times per prompt. Record whether the outcome was right, whether the result was accepted, tokens, time and rework.

- **Adopt a cut** if it uses fewer tokens and no case gets worse.
- **Adopt extra guidance** if it fixes a failure we saw in the shared prompt.
- **Otherwise keep the shared prompt.** "No class-specific text needed" is a valid result.

Three runs will catch large regressions and miss small ones. After each change, watch rework over the next ten features.

## Acceptance

| # | Check |
|---|---|
| 1 | Every prompt, persona and skill file has a named reader or is deleted |
| 2 | A test fails when a bundled skill file has no reader. It extends the assessment check from E07-F45 |
| 3 | Both pilot prompts have recorded before and after results |
| 4 | Each class block that ships points to the comparison that justified it |
| 5 | Contract text is identical across classes, checked by a test |

## Order

Steps 1 and 2 don't depend on routing and can start now. Step 3 needs E07-F46. Size L, delivered as audit, trim, then class guidance, stopping early if the measurements don't support the next step.

## Not included

A prompt per model, automatic prompt tuning, and rewriting every prompt at once. TD-279 covers over-engineered code and workflow gates. If the audit finds one, it is recorded there.

## Owner decision

**How much may the trials spend?** Two prompts, two versions, three classes, four cases and three runs come to 144 runs. Recommended: start with 24, covering old and new `task/development` on Sonnet, then decide whether to go on.
