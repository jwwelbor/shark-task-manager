package gaterun

// PersistenceState tracks the lifecycle stage of a persisted gate result.
type PersistenceState string

const (
	PersistenceStatePending      PersistenceState = "pending"
	PersistenceStateComplete     PersistenceState = "persistence_complete"
	PersistenceStateTransitioned PersistenceState = "transition_applied"
)

// RetirementState records worker-retirement progress.
type RetirementState string

const (
	RetirementUnknown RetirementState = "unknown"
	RetirementPending RetirementState = "pending"
	RetirementRetired RetirementState = "retired"
)

// StatusProjection reports run persistence and worker-retirement status.
type StatusProjection struct {
	RunID            string           `json:"run_id"`
	EntityKey        string           `json:"entity_key"`
	PersistenceState PersistenceState `json:"persistence_state"`
	WorkerPhase      string           `json:"worker_phase,omitempty"`
	NestedOperation  string           `json:"nested_operation,omitempty"`
	RetirementState  RetirementState  `json:"retirement_state"`
	ElapsedSeconds   float64          `json:"elapsed_seconds"`
	ResultLocation   string           `json:"result_location,omitempty"`
	CompletedCount   int              `json:"completed_suboperation_count"`
}
