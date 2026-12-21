# Core Domain & Service Class Diagrams

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:52:00-06:00

## 1. Polymorphic Domain Model Hierarchy (`internal/models/`)

```mermaid
classDiagram
    class Entity {
        <<interface>>
        +GetID() int64
        +GetKey() string
        +GetTitle() string
        +GetSlug() string
        +GetEntityType() EntityType
        +GetStatus() string
        +SetStatus(string)
        +GetContextData() *string
        +GetSize() *int
        +Validate() error
    }

    class BaseEntity {
        +ID int64
        +Key string
        +Title string
        +Slug *string
        +Description *string
        +FilePath *string
        +ContextData *string
        +Size *int
        +CreatedAt time.Time
        +UpdatedAt time.Time
    }

    class Epic {
        +Status EpicStatus
        +Priority Priority
        +BusinessValue *Priority
    }
    class Feature {
        +EpicID int64
        +Status FeatureStatus
        +StatusOverride bool
        +ProgressPct float64
        +ExecutionOrder *int
    }
    class Task {
        +FeatureID int64
        +Status TaskStatus
        +AgentType *string
        +Priority int
        +ExecutionOrder *int
        +StartedAt sql.NullTime
        +CompletedAt sql.NullTime
    }
    class Bug {
        +Status BugStatus
        +Severity BugSeverity
        +LinkedEntityType *string
        +LinkedEntityKey *string
    }
    class ChangeCard {
        +Status ChangeCardStatus
        +Priority int
        +EpicID *int64
        +FeatureID *int64
        +RelatedTaskID *int64
    }
    class TechDebt {
        +Status TechDebtStatus
        +Category TechDebtCategory
        +Severity TechDebtSeverity
        +EffortEstimate *string
    }
    class Question {
        +Status QuestionStatus
        +Summary string
        +Blocking bool
        +Requester string
    }
    class Sprint {
        +Key string
        +Name string
        +StartDate time.Time
        +EndDate time.Time
        +Status SprintStatus
    }
    class Idea {
        +Key string
        +Status IdeaStatus
        +ConvertedToType *string
        +ConvertedToKey *string
    }

    Entity <|.. Epic
    Entity <|.. Feature
    Entity <|.. Task
    Entity <|.. Bug
    Entity <|.. ChangeCard
    Entity <|.. TechDebt
    Entity <|.. Question
    Entity <|.. Sprint
    Entity <|.. Idea

    BaseEntity <|-- Epic : embeds
    BaseEntity <|-- Feature : embeds
    BaseEntity <|-- Task : embeds
    BaseEntity <|-- Bug : embeds
    BaseEntity <|-- ChangeCard : embeds
    BaseEntity <|-- TechDebt : embeds
    BaseEntity <|-- Question : embeds

    Epic "1" --> "*" Feature : epic_id
    Feature "1" --> "*" Task : feature_id
```

---

## 2. Polymorphic Transition & Dispatcher Abstractions

```mermaid
classDiagram
    class EntityRegistry {
        -mu sync.RWMutex
        -repos map~EntityType,EntityRepository~
        +Register(EntityType, EntityRepository)
        +GetRepository(EntityType) EntityRepository
        +MustGetRepository(EntityType) EntityRepository
    }

    class EntityRepository {
        <<interface>>
        +GetByKey(ctx, key) Entity
        +GetByID(ctx, id) Entity
        +UpdateStatus(ctx, id, status) error
        +Update(ctx, entity) error
        +GetContextData(ctx, id) *string
        +UpdateContextData(ctx, id, data) error
    }

    class EntityTxRepository {
        <<interface>>
        +GetByKeyTx(ctx, tx, key) Entity
        +GetByIDTx(ctx, tx, id) Entity
        +UpdateStatusTx(ctx, tx, id, status) error
        +UpdateStatusIfCurrentTx(ctx, tx, id, expected, new) bool
    }

    class entityAdapter~PT,S~ {
        -repo any
        -emulateContextData bool
    }

    class taskEntityRepoAdapter {
        -tx *sql.Tx
        +UpdateStatusIfCurrentTx(...)
    }

    class transactionalEntityRepo {
        -inner EntityRepository
        -tx *sql.Tx
    }

    class EntityService {
        -workflowSvc *workflow.Service
        -historyRecorder EntityHistoryRecorder
        -advanceGuard AdvanceGuardRecorder
        -questionBlocker ReviewReworkQuestionBlocker
        +ForLevel(level) *EntityService
        +TransitionStatus(ctx, repo, key, target, opts) TransitionResult
    }

    class AgentDispatcher {
        <<interface>>
        +Dispatch(ctx, DispatchInput) DispatchResult
        +BuildCommand(DispatchInput) string
        +Name() string
    }
    class RouteAwareDispatcher {
        <<interface>>
        +Capabilities() AdapterCapabilities
        +PrepareAttempt(DispatchInput) PreparedAttempt
    }
    class ClaudeDispatcher
    class CodexDispatcher
    class CopilotDispatcher

    EntityRegistry o-- EntityRepository
    EntityRepository <|.. entityAdapter
    EntityTxRepository <|.. entityAdapter
    EntityRepository <|.. taskEntityRepoAdapter
    EntityRepository <|.. transactionalEntityRepo
    transactionalEntityRepo o-- EntityRepository : decorates
    EntityService ..> EntityRepository : transitions via

    AgentDispatcher <|-- RouteAwareDispatcher
    RouteAwareDispatcher <|.. ClaudeDispatcher
    RouteAwareDispatcher <|.. CodexDispatcher
    RouteAwareDispatcher <|.. CopilotDispatcher
```
