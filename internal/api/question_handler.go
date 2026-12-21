package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// questionListQueryKeys is the complete public query contract for the
// Question collection. Keep this deliberately finite: accepting a parameter
// that the service cannot honor makes a request look filtered when it is not.
var questionListQueryKeys = map[string]struct{}{
	"status": {}, "requester": {}, "blocking": {}, "limit": {}, "offset": {},
}

// QuestionServicer is the finite service seam used by QuestionHandler.
type QuestionServicer interface {
	CreateQuestion(context.Context, services.CreateQuestionInput) (*models.Question, error)
	GetQuestion(context.Context, string) (*models.Question, error)
	ListQuestions(context.Context, services.QuestionListFilter) ([]*models.Question, error)
	UpdateQuestion(context.Context, string, services.QuestionUpdates) (*models.Question, error)
	DeleteQuestion(context.Context, string) error
	TransitionStatus(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error)
	GetNextStatus(context.Context, string) (*services.NextStatusInfo, error)
	ConfigureWorkflow(context.Context, services.ConfigureWorkflowInput) (*models.Question, error)
	RecordResponse(context.Context, services.RecordQuestionResponseInput) (*models.Question, error)
	Resolve(context.Context, services.ResolveQuestionInput) (*models.Question, error)
	Withdraw(context.Context, services.WithdrawQuestionInput) (*models.Question, error)
	Supersede(context.Context, services.SupersedeQuestionInput) (*models.Question, error)
	ListOpenQuestionsByResponder(context.Context, string, int, int) ([]models.QuestionProjection, error)
	ListQuestionsBlocking(context.Context, models.EntityType, string, int, int) ([]*services.QuestionBlock, error)
	ReadQuestionFull(context.Context, string, string) (*models.QuestionFullProjection, error)
}

// QuestionHandler serves the Question HTTP transport over a QuestionServicer.
type QuestionHandler struct{ svc QuestionServicer }

// NewQuestionHandler constructs a QuestionHandler bound to svc.
func NewQuestionHandler(svc QuestionServicer) *QuestionHandler {
	if svc == nil {
		panic("QuestionHandler: svc is required")
	}
	return &QuestionHandler{svc: svc}
}

// RegisterRoutes mounts every Question HTTP route on mux.
func (h *QuestionHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/questions", h.ListQuestions)
	mux.HandleFunc("POST /api/v1/questions", h.CreateQuestion)
	mux.HandleFunc("GET /api/v1/questions/open-by-responder", h.ListOpenQuestionsByResponder)
	mux.HandleFunc("GET /api/v1/questions/blocking-for", h.ListQuestionsBlocking)
	mux.HandleFunc("GET /api/v1/questions/{key}/full", h.GetQuestionFull)
	mux.HandleFunc("GET /api/v1/questions/{key}", h.GetQuestion)
	mux.HandleFunc("PATCH /api/v1/questions/{key}", h.UpdateQuestion)
	mux.HandleFunc("DELETE /api/v1/questions/{key}", h.DeleteQuestion)
	mux.HandleFunc("GET /api/v1/questions/{key}/next-status", h.GetNextStatus)
	mux.HandleFunc("POST /api/v1/questions/{key}/transition", h.TransitionStatus)
	mux.HandleFunc("POST /api/v1/questions/{key}/workflow", h.ConfigureWorkflow)
	mux.HandleFunc("POST /api/v1/questions/{key}/response", h.RecordResponse)
	mux.HandleFunc("POST /api/v1/questions/{key}/resolve", h.Resolve)
	mux.HandleFunc("POST /api/v1/questions/{key}/withdraw", h.Withdraw)
	mux.HandleFunc("POST /api/v1/questions/{key}/supersede", h.Supersede)
}

var (
	openQuestionQueryKeys     = map[string]struct{}{"responder": {}, "limit": {}, "offset": {}}
	blockingQuestionQueryKeys = map[string]struct{}{"entity_key": {}, "limit": {}, "offset": {}}
	fullQuestionQueryKeys     = map[string]struct{}{"actor": {}}
)

// ListOpenQuestionsByResponder exposes the bounded compact focused read.
func (h *QuestionHandler) ListOpenQuestionsByResponder(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if err := validateQuestionReadQuery(query, openQuestionQueryKeys); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	responder, err := requiredQuestionReadIdentity(query, "responder")
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, offset, err := questionReadPage(query)
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	questions, err := h.svc.ListOpenQuestionsByResponder(r.Context(), responder, limit, offset)
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, questions)
}

// ListQuestionsBlocking exposes the direct I-03 compact handoff. Target
// existence and F03 qualification remain service responsibilities.
func (h *QuestionHandler) ListQuestionsBlocking(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if err := validateQuestionReadQuery(query, blockingQuestionQueryKeys); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	rawKey, err := requiredQuestionReadText(query, "entity_key")
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	targetType, targetKey, err := focusedQuestionTarget(rawKey)
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, offset, err := questionReadPage(query)
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	blocks, err := h.svc.ListQuestionsBlocking(r.Context(), targetType, targetKey, limit, offset)
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, blocks)
}

// GetQuestionFull is separate from GetQuestion so generic reads remain compact.
func (h *QuestionHandler) GetQuestionFull(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if err := validateQuestionReadQuery(query, fullQuestionQueryKeys); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	actor, err := requiredQuestionReadIdentity(query, "actor")
	if err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	full, err := h.svc.ReadQuestionFull(r.Context(), pathParam(r, "key"), actor)
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, full)
}

// ConfigureWorkflow sets a Question's resolution owner and responder order.
// POST /api/v1/questions/{key}/workflow
func (h *QuestionHandler) ConfigureWorkflow(w http.ResponseWriter, r *http.Request) {
	var req configureQuestionWorkflowRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	owner, ok := requiredQuestionRequestField(w, "resolution_owner", req.ResolutionOwner)
	if !ok {
		return
	}
	if len(req.Responders) == 0 {
		respondError(w, http.StatusBadRequest, "responders are required")
		return
	}
	question, err := h.svc.ConfigureWorkflow(r.Context(), services.ConfigureWorkflowInput{Key: pathParam(r, "key"), ResolutionOwner: owner, Responders: req.Responders})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(question))
}

// RecordResponse persists the current responder's answer.
// POST /api/v1/questions/{key}/response
func (h *QuestionHandler) RecordResponse(w http.ResponseWriter, r *http.Request) {
	var req questionResponseRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	session, ok := requiredQuestionRequestField(w, "session", req.Session)
	if !ok {
		return
	}
	responder, ok := requiredQuestionRequestField(w, "responder", req.Responder)
	if !ok {
		return
	}
	summary, ok := requiredQuestionRequestField(w, "summary", req.Summary)
	if !ok {
		return
	}
	evidencePointer, ok := requiredQuestionRequestField(w, "evidence_pointer", req.EvidencePointer)
	if !ok {
		return
	}
	question, err := h.svc.RecordResponse(r.Context(), services.RecordQuestionResponseInput{Key: pathParam(r, "key"), SessionID: session, Responder: responder, Summary: summary, EvidencePointer: evidencePointer})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(question))
}

// Resolve closes a fully-answered Question with classified resolution evidence.
// POST /api/v1/questions/{key}/resolve
func (h *QuestionHandler) Resolve(w http.ResponseWriter, r *http.Request) {
	var req resolveQuestionRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	owner, ok := requiredQuestionRequestField(w, "owner", req.Owner)
	if !ok {
		return
	}
	kind, ok := requiredQuestionRequestField(w, "resolution_kind", req.ResolutionKind)
	if !ok {
		return
	}
	pointer := ""
	if req.ResolutionPointer != nil {
		pointer = *req.ResolutionPointer
	}
	if kind != "no_lasting_consequence" && pointer == "" {
		respondError(w, http.StatusBadRequest, "resolution_pointer is required")
		return
	}
	question, err := h.svc.Resolve(r.Context(), services.ResolveQuestionInput{Key: pathParam(r, "key"), Owner: owner, Kind: kind, Pointer: pointer})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(question))
}

// Withdraw closes an eligible Question with a bounded reason.
// POST /api/v1/questions/{key}/withdraw
func (h *QuestionHandler) Withdraw(w http.ResponseWriter, r *http.Request) {
	var req closeQuestionRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	owner, ok := requiredQuestionRequestField(w, "owner", req.Owner)
	if !ok {
		return
	}
	reason, ok := requiredQuestionRequestField(w, "reason", req.Reason)
	if !ok {
		return
	}
	question, err := h.svc.Withdraw(r.Context(), services.WithdrawQuestionInput{Key: pathParam(r, "key"), Owner: owner, Reason: reason})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(question))
}

// Supersede closes an eligible Question in favor of another existing Question.
// POST /api/v1/questions/{key}/supersede
func (h *QuestionHandler) Supersede(w http.ResponseWriter, r *http.Request) {
	var req closeQuestionRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	owner, ok := requiredQuestionRequestField(w, "owner", req.Owner)
	if !ok {
		return
	}
	reason, ok := requiredQuestionRequestField(w, "reason", req.Reason)
	if !ok {
		return
	}
	supersededBy, ok := requiredQuestionRequestField(w, "superseded_by", req.SupersededBy)
	if !ok {
		return
	}
	question, err := h.svc.Supersede(r.Context(), services.SupersedeQuestionInput{Key: pathParam(r, "key"), Owner: owner, Reason: reason, SupersededBy: supersededBy})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(question))
}

// CreateQuestion creates a new Question in draft status.
// POST /api/v1/questions
func (h *QuestionHandler) CreateQuestion(w http.ResponseWriter, r *http.Request) {
	var req questionRequest
	if !decodeStrictJSONBody(w, r, &req, "title, summary, and requester are required") {
		return
	}
	if req.Title == nil || req.Summary == nil || req.Requester == nil {
		respondError(w, http.StatusBadRequest, "title, summary, and requester are required")
		return
	}
	q, err := h.svc.CreateQuestion(r.Context(), services.CreateQuestionInput{Title: *req.Title, Summary: *req.Summary, Requester: *req.Requester, Description: valueOrEmpty(req.Description), Blocking: boolOrFalse(req.Blocking)})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	w.Header().Set("Location", "/api/v1/questions/"+q.Key)
	respondJSON(w, http.StatusCreated, models.ProjectQuestion(q))
}

// GetNextStatus returns the available transitions for a Question.
// GET /api/v1/questions/{key}/next-status
func (h *QuestionHandler) GetNextStatus(w http.ResponseWriter, r *http.Request) {
	info, err := h.svc.GetNextStatus(r.Context(), pathParam(r, "key"))
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, info)
}

// TransitionStatus applies the finite Question draft-to-archived transition.
// POST /api/v1/questions/{key}/transition
func (h *QuestionHandler) TransitionStatus(w http.ResponseWriter, r *http.Request) {
	var req TransitionStatusRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	if req.TargetStatus == "" {
		respondError(w, http.StatusBadRequest, "target_status is required")
		return
	}
	result, err := h.svc.TransitionStatus(r.Context(), pathParam(r, "key"), req.TargetStatus, services.TransitionOptions{
		Force: req.Force, Reason: req.Reason, Agent: req.Agent, SessionID: req.SessionID,
		FromStatus: req.FromStatus, Outcome: req.Outcome, ForceRepeat: req.ForceRepeat, GuardAdvance: req.GuardAdvance,
	})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, result)
}

// GetQuestion returns the compact base-record projection for one Question.
// GET /api/v1/questions/{key}
func (h *QuestionHandler) GetQuestion(w http.ResponseWriter, r *http.Request) {
	q, err := h.svc.GetQuestion(r.Context(), pathParam(r, "key"))
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(q))
}

// ListQuestions returns a filtered, bounded page of compact Question projections.
// GET /api/v1/questions
func (h *QuestionHandler) ListQuestions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := validateQuestionListQuery(q); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	f := services.QuestionListFilter{Limit: 50}
	if v := q.Get("status"); v != "" {
		s := models.QuestionStatus(v)
		f.Status = &s
	}
	if v := q.Get("requester"); v != "" {
		f.Requester = &v
	}
	if v := q.Get("blocking"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			respondError(w, http.StatusBadRequest, "blocking must be boolean")
			return
		}
		f.Blocking = &b
	}
	for _, pair := range []struct {
		name string
		dest *int
	}{{"limit", &f.Limit}, {"offset", &f.Offset}} {
		if v := q.Get(pair.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				respondError(w, http.StatusBadRequest, pair.name+" must be an integer")
				return
			}
			*pair.dest = n
		}
	}
	qs, err := h.svc.ListQuestions(r.Context(), f)
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestions(qs))
}

// UpdateQuestion applies the finite mutable base-record fields; status is a
// forbidden PATCH member (workflow commands own status transitions).
// PATCH /api/v1/questions/{key}
func (h *QuestionHandler) UpdateQuestion(w http.ResponseWriter, r *http.Request) {
	var req questionUpdateRequest
	if !decodeQuestionOperation(w, r, &req) {
		return
	}
	if req.Status != nil {
		respondError(w, http.StatusBadRequest, "status is not an updatable Question field")
		return
	}
	q, err := h.svc.UpdateQuestion(r.Context(), pathParam(r, "key"), services.QuestionUpdates{Title: req.Title, Summary: req.Summary, Requester: req.Requester, Description: req.Description, Blocking: req.Blocking})
	if err != nil {
		handleServiceError(w, err, "question")
		return
	}
	respondJSON(w, http.StatusOK, models.ProjectQuestion(q))
}

// DeleteQuestion resolves a Question by key and deletes it.
// DELETE /api/v1/questions/{key}
func (h *QuestionHandler) DeleteQuestion(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DeleteQuestion(r.Context(), pathParam(r, "key")); err != nil {
		handleServiceError(w, err, "question")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var _ QuestionServicer = (*services.QuestionService)(nil)
