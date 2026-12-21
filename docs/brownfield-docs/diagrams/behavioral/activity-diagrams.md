# Behavioral Activity Diagrams

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:52:00-06:00

## 1. `shark plan` Read-Only Selection Activity Flow

```mermaid
flowchart TD
    START([shark plan invocation]) --> ARGS{"Argument shape?"}

    ARGS -->|"No args (portfolio)"| PORT["PortfolioAdviceService.Advise()<br/>Single snapshot + active claims + dep graph"]
    PORT --> P_CHK{"EvidenceComplete &&<br/>cycle-free Ordering?"}
    P_CHK -->|No| P_PAUSE(["Emit pause + warnings"])
    P_CHK -->|Yes| P_FILT["Filter DependencyLayers:<br/>eligible && no ActiveWork<br/>Narrow by RoadmapLayers -> Priority"]
    P_FILT --> P_OUT(["Emit select_epic / parallel_candidates / pause"])

    ARGS -->|"sprint or S###"| SPR["SprintService.SelectSprint()"]
    SPR --> S_FILT["Filter by pull workflow, active claims,<br/>QuestionBlocker & SprintAdmission (+ overrides)"]
    S_FILT --> S_SORT["Sort by (sprint_order, execution_order,<br/>priority, assigned_at)"]
    S_SORT --> S_OUT(["Emit sprint candidate selection"])

    ARGS -->|"bugs / change-cards / tech-debt"| SA["StandalonePlanningService.Plan()"]
    SA --> SA_LAY["Rank by severity/priority;<br/>exclude unmet hard deps & claims -> Layers"]
    SA_LAY --> SA_NEXT["Resolve first spawn_agent layer via resolveNext"]
    SA_NEXT --> SA_OUT(["Emit NextResponse or ParallelPlanResponse"])

    ARGS -->|"Entity key (E## / F## / T-...)"| KEY["Attach planOverlay (in-memory virtualTransitioner)"]
    KEY --> K_SIM["Simulate advance_status hops in memory<br/>(stop on cycle / parking / evidence gate)"]
    K_SIM --> K_ACT{"Resolved action?"}
    K_ACT -->|cascade| K_HIER["tryPlanHierarchy: 1-level edge-less direct children"]
    K_HIER --> K_OUT(["Emit select_feature / select_task / parallel_candidates"])
    K_ACT -->|spawn_agent| K_PROMPT(["Emit rendered dispatch prompt (no DB writes)"])
    K_ACT -->|pause / archive| K_STOP(["Emit pause / archive"])
```

---

## 2. Sprint Close & Carryover Activity Flow (`SprintService.CloseSprintWithCarryover`)

```mermaid
flowchart TD
    S0([shark sprint close S###]) --> S1{"Sprint in execution phase?"}
    S1 -->|No| ERR1([Reject: invalid sprint phase])
    S1 -->|Yes| S2["Classify active assignments via each entity's workflow (isTerminal)"]
    S2 --> S3["Begin SQLite Transaction"]
    S3 --> S4{"Latest SprintGoalReview<br/>outcome == accepted?"}
    S4 -->|No| RB([Rollback & Reject])
    S4 -->|Yes| S5{"CarryoverMode?"}
    S5 -->|CarryoverNext| S6["Find or auto-create next planning sprint<br/>(NOTE: auto-create currently runs non-TX)"]
    S6 --> S7["ReassignToSprintTx incomplete items<br/>preserving (sprint_order, assigned_at, id)"]
    S5 -->|CarryoverBacklog| S8["DropAssignmentsTx<br/>(set removed_at, clear sprint_order)"]
    S7 --> S9["UpdateStatusTx -> CompletedSprintStatus<br/>+ CreateCompletionTx snapshot"]
    S8 --> S9
    S9 --> S10([Commit Transaction & Return Summary])
```
