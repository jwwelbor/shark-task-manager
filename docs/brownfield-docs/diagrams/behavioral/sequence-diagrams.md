# Behavioral Sequence Diagrams

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:52:00-06:00

For detailed step-by-step descriptions of the status transition, `shark next`, and `shark run` flows, see [Workflows](../../behavior/workflows.md). Below are additional core interaction sequences: **GateResult v1 Transactional Persistence** and **Question Blocking & Resolution**.

---

## 1. GateResult v1 Atomic Persistence & Two-Phase Lease Retirement

```mermaid
sequenceDiagram
    participant RC as RunController
    participant GP as gatepersist.Coordinator
    participant DB as SQLite / Turso (TX)
    participant Note as EntityNoteRepository
    participant ES as EntityService (Rework & Main)
    participant FTS as SearchIndexer
    participant Claim as ClaimService

    RC->>GP: Persist(req, RetirementConfirmed=false)
    GP->>GP: Compute operation_digest + validate GateResult role & kickbacks
    GP->>GP: Run BeforeTransition hook (pre-TX)
    GP->>DB: BeginTx()
    GP->>Note: ListNotesWithTx (check idempotent replay / digest conflict)
    GP->>Note: Write gate_summary + no_kickback_reason + review-finding notes
    loop Each child kickback
        GP->>ES: TransitionReviewReworkWithTx (checks QuestionBlocker + VerifySessionWithTx)
    end
    GP->>ES: TransitionWithTx (guarded main entity status transition)
    GP->>GP: PreCommitVerifier()
    alt PreCommitVerifier fails
        GP->>DB: Rollback()
        GP-->>RC: PreCommitVerificationError -> PauseReasonUncertainMutation
    else PreCommitVerifier succeeds
        GP->>DB: Commit()
        GP->>FTS: Execute post-commit FTS5 callbacks
        GP-->>RC: Result (Persisted=true)
        opt stopsRun && OwnsLease
            RC->>RC: Finalize AttemptRecord -> terminal
            RC->>GP: Persist(RetirementConfirmed=true, RunConcluded=true)
            GP->>Claim: Release(entityKey, sessionID)
        end
    end
```

---

## 2. Question Blocking, Answering & Unblocking Sequence

```mermaid
sequenceDiagram
    actor Req as Requester / Coordinator
    actor Resp as Responder Agent
    actor Owner as Resolution Owner
    participant QS as QuestionService
    participant QWS as QuestionWorkflowService
    participant Claim as ClaimService
    participant QB as QuestionBlocker
    participant Next as shark next / Sprint / Rework

    Req->>QS: CreateQuestion (status = draft)
    Req->>QWS: ConfigureWorkflow(resolution_owner, responders[]) -> status = open
    Req->>QS: Link(Q001 --question_blocks--> T-E07-F01-001)

    Next->>QB: Check(task, T-E07-F01-001)
    QB-->>Next: QuestionBlock{Q001, open} -> PAUSE / REJECT

    Resp->>Claim: Claim(question, Q001) -> session_id
    Resp->>QWS: RecordResponse(session_id, responder, summary, evidence_pointer)
    QWS->>Claim: Verify active claim & current_responder
    QWS->>QWS: open -> answering -> ready_for_resolution (when final responder done)

    Owner->>QWS: Resolve(owner, resolution_kind, validated destination)
    QWS->>QS: status = resolved (terminal)

    Next->>QB: Check(task, T-E07-F01-001)
    QB-->>Next: nil (unblocked)
```
