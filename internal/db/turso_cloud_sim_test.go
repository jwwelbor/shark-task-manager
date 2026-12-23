package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type simPipelineReq struct {
	Baton    string         `json:"baton,omitempty"`
	Requests []simStreamReq `json:"requests"`
}

type simStreamReq struct {
	Type  string    `json:"type"`
	Stmt  *simStmt  `json:"stmt,omitempty"`
	Batch *simBatch `json:"batch,omitempty"`
}

type simStmt struct {
	SQL       string        `json:"sql"`
	Args      []simValue    `json:"args,omitempty"`
	NamedArgs []simNamedArg `json:"named_args,omitempty"`
	WantRows  bool          `json:"want_rows"`
}

type simNamedArg struct {
	Name  string   `json:"name"`
	Value simValue `json:"value"`
}

type simValue struct {
	Type   string `json:"type"`
	Value  any    `json:"value,omitempty"`
	Base64 string `json:"base64,omitempty"`
}

type simBatch struct {
	Steps []simBatchStep `json:"steps"`
}

type simBatchStep struct {
	Stmt      simStmt       `json:"stmt"`
	Condition *simCondition `json:"condition,omitempty"`
}

type simCondition struct {
	Type string        `json:"type"`
	Step *int          `json:"step,omitempty"`
	Cond *simCondition `json:"cond,omitempty"`
}

type simPipelineResp struct {
	Baton   string          `json:"baton,omitempty"`
	Results []simStreamResp `json:"results"`
}

type simStreamResp struct {
	Type     string     `json:"type"`
	Response *simInner  `json:"response,omitempty"`
	Error    *simErrObj `json:"error,omitempty"`
}

type simInner struct {
	Type   string `json:"type"`
	Result any    `json:"result,omitempty"`
}

type simErrObj struct {
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

type simCol struct {
	Name     *string `json:"name"`
	DeclType *string `json:"decltype"`
}

type simStmtResult struct {
	Cols             []simCol     `json:"cols"`
	Rows             [][]simValue `json:"rows"`
	AffectedRowCount int64        `json:"affected_row_count"`
	LastInsertRowID  *string      `json:"last_insert_rowid"`
}

type simBatchResult struct {
	StepResults []*simStmtResult `json:"step_results"`
	StepErrors  []*simErrObj     `json:"step_errors"`
}

type simStream struct {
	conn *sql.Conn
	inTx bool
}

// tursoCloudSimulator models live Turso Cloud Hrana v2 /v2/pipeline semantics:
// every new stream starts with PRAGMA foreign_keys = ON, and every response
// ending outside an open BEGIN transaction closes the stream and omits baton.
type tursoCloudSimulator struct {
	db      *sql.DB
	server  *httptest.Server
	mu      sync.Mutex
	streams map[string]*simStream
	nextID  atomic.Uint64
}

func startTursoCloudSimulator(t *testing.T) (*tursoCloudSimulator, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "turso-sim.db")
	sqlDB, err := sql.Open("sqlite", "file:"+dbPath+"?_busy_timeout=5000&_journal_mode=WAL&_foreign_keys=on")
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(16)

	sim := &tursoCloudSimulator{
		db:      sqlDB,
		streams: make(map[string]*simStream),
	}
	sim.server = httptest.NewServer(http.HandlerFunc(sim.handlePipeline))
	t.Cleanup(func() {
		sim.server.Close()
		sim.closeAllStreams()
		_ = sqlDB.Close()
	})
	return sim, dbPath
}

func (s *tursoCloudSimulator) closeAllStreams() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, st := range s.streams {
		if st.inTx {
			_, _ = st.conn.ExecContext(context.Background(), "ROLLBACK")
		}
		_ = st.conn.Close()
		delete(s.streams, id)
	}
}

func (s *tursoCloudSimulator) acquireStream(ctx context.Context, baton string) (*simStream, string, error) {
	if baton != "" {
		s.mu.Lock()
		st, ok := s.streams[baton]
		if ok {
			delete(s.streams, baton)
		}
		s.mu.Unlock()
		if !ok {
			return nil, "", fmt.Errorf("STREAM_EXPIRED")
		}
		return st, baton, nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, "", err
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	id := fmt.Sprintf("baton-%d", s.nextID.Add(1))
	return &simStream{conn: conn}, id, nil
}

func (s *tursoCloudSimulator) finishStream(id string, st *simStream, explicitClose bool) string {
	if explicitClose || !st.inTx {
		if st.inTx {
			_, _ = st.conn.ExecContext(context.Background(), "ROLLBACK")
		}
		_ = st.conn.Close()
		return ""
	}
	s.mu.Lock()
	s.streams[id] = st
	s.mu.Unlock()
	return id
}

func (s *tursoCloudSimulator) handlePipeline(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v2/pipeline" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var req simPipelineReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeSimJSON(w, http.StatusBadRequest, simErrObj{Message: err.Error()})
		return
	}
	st, id, err := s.acquireStream(r.Context(), req.Baton)
	if err != nil {
		if err.Error() == "STREAM_EXPIRED" {
			writeSimJSON(w, http.StatusBadRequest, simErrObj{Code: "STREAM_EXPIRED", Message: "stream expired"})
			return
		}
		writeSimJSON(w, http.StatusInternalServerError, simErrObj{Message: err.Error()})
		return
	}
	resp, explicitClose := s.runStreamRequests(r.Context(), st, req.Requests)
	resp.Baton = s.finishStream(id, st, explicitClose)
	writeSimJSON(w, http.StatusOK, resp)
}

func (s *tursoCloudSimulator) runStreamRequests(ctx context.Context, st *simStream, reqs []simStreamReq) (simPipelineResp, bool) {
	resp := simPipelineResp{Results: make([]simStreamResp, 0, len(reqs))}
	explicitClose := false
	for _, item := range reqs {
		switch item.Type {
		case "close":
			explicitClose = true
			resp.Results = append(resp.Results, simStreamResp{Type: "ok", Response: &simInner{Type: "close"}})
		case "execute":
			resp.Results = append(resp.Results, execSimItem(ctx, st, item.Stmt))
		case "batch":
			resp.Results = append(resp.Results, execSimBatch(ctx, st, item.Batch))
		default:
			resp.Results = append(resp.Results, simStreamResp{Type: "error", Error: &simErrObj{Message: "unsupported request type: " + item.Type}})
		}
	}
	return resp, explicitClose
}

func execSimItem(ctx context.Context, st *simStream, stmt *simStmt) simStreamResp {
	if stmt == nil {
		return simStreamResp{Type: "error", Error: &simErrObj{Message: "nil stmt"}}
	}
	res, err := runSimStmt(ctx, st, *stmt)
	if err != nil {
		return simStreamResp{Type: "error", Error: &simErrObj{Message: err.Error()}}
	}
	return simStreamResp{Type: "ok", Response: &simInner{Type: "execute", Result: res}}
}

func execSimBatch(ctx context.Context, st *simStream, batch *simBatch) simStreamResp {
	if batch == nil {
		return simStreamResp{Type: "error", Error: &simErrObj{Message: "nil batch"}}
	}
	out := &simBatchResult{
		StepResults: make([]*simStmtResult, len(batch.Steps)),
		StepErrors:  make([]*simErrObj, len(batch.Steps)),
	}
	okSteps := make([]bool, len(batch.Steps))
	for i, step := range batch.Steps {
		if !evalSimCond(step.Condition, okSteps) {
			continue
		}
		res, err := runSimStmt(ctx, st, step.Stmt)
		if err != nil {
			out.StepErrors[i] = &simErrObj{Message: err.Error()}
			continue
		}
		out.StepResults[i] = res
		okSteps[i] = true
	}
	return simStreamResp{Type: "ok", Response: &simInner{Type: "batch", Result: out}}
}

func evalSimCond(cond *simCondition, okSteps []bool) bool {
	if cond == nil {
		return true
	}
	switch cond.Type {
	case "ok":
		return cond.Step != nil && *cond.Step >= 0 && *cond.Step < len(okSteps) && okSteps[*cond.Step]
	case "not":
		return !evalSimCond(cond.Cond, okSteps)
	default:
		return false
	}
}

func runSimStmt(ctx context.Context, st *simStream, stmt simStmt) (*simStmtResult, error) {
	args, err := decodeSimArgs(stmt)
	if err != nil {
		return nil, err
	}
	if stmt.WantRows {
		res, err := querySimStmt(ctx, st.conn, stmt.SQL, args)
		if err == nil {
			updateSimTxState(st, stmt.SQL)
		}
		return res, err
	}
	res, err := st.conn.ExecContext(ctx, stmt.SQL, args...)
	if err != nil {
		return nil, err
	}
	updateSimTxState(st, stmt.SQL)
	affected, _ := res.RowsAffected()
	lastID, _ := res.LastInsertId()
	var lastIDStr *string
	if lastID > 0 {
		s := strconv.FormatInt(lastID, 10)
		lastIDStr = &s
	}
	return &simStmtResult{
		Cols:             []simCol{},
		Rows:             [][]simValue{},
		AffectedRowCount: affected,
		LastInsertRowID:  lastIDStr,
	}, nil
}

func querySimStmt(ctx context.Context, conn *sql.Conn, query string, args []any) (*simStmtResult, error) {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := &simStmtResult{Cols: make([]simCol, len(cols)), Rows: [][]simValue{}}
	for i, name := range cols {
		n := name
		out.Cols[i] = simCol{Name: &n}
	}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]simValue, len(cols))
		for i, v := range vals {
			row[i] = encodeSimValue(v)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, rows.Err()
}

func updateSimTxState(st *simStream, rawSQL string) {
	upper := strings.ToUpper(strings.TrimSpace(rawSQL))
	switch {
	case strings.HasPrefix(upper, "BEGIN"):
		st.inTx = true
	case strings.HasPrefix(upper, "COMMIT"), strings.HasPrefix(upper, "END"), strings.HasPrefix(upper, "ROLLBACK"):
		st.inTx = false
	}
}

func decodeSimArgs(stmt simStmt) ([]any, error) {
	if len(stmt.NamedArgs) > 0 {
		out := make([]any, 0, len(stmt.NamedArgs))
		for _, na := range stmt.NamedArgs {
			v, err := decodeSimValue(na.Value)
			if err != nil {
				return nil, err
			}
			out = append(out, sql.Named(na.Name, v))
		}
		return out, nil
	}
	out := make([]any, len(stmt.Args))
	for i, a := range stmt.Args {
		v, err := decodeSimValue(a)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func decodeSimValue(v simValue) (any, error) {
	switch v.Type {
	case "null":
		return nil, nil
	case "integer":
		s := fmt.Sprint(v.Value)
		return strconv.ParseInt(s, 10, 64)
	case "float":
		f, ok := v.Value.(float64)
		if !ok {
			return nil, fmt.Errorf("invalid float value: %T", v.Value)
		}
		return f, nil
	case "text":
		s, ok := v.Value.(string)
		if !ok {
			return nil, fmt.Errorf("invalid text value: %T", v.Value)
		}
		return s, nil
	case "blob":
		return base64.RawStdEncoding.DecodeString(strings.TrimRight(v.Base64, "="))
	default:
		return nil, fmt.Errorf("unsupported sim value type: %s", v.Type)
	}
}

func encodeSimValue(v any) simValue {
	switch x := v.(type) {
	case nil:
		return simValue{Type: "null"}
	case int64:
		return simValue{Type: "integer", Value: strconv.FormatInt(x, 10)}
	case float64:
		return simValue{Type: "float", Value: x}
	case bool:
		if x {
			return simValue{Type: "integer", Value: "1"}
		}
		return simValue{Type: "integer", Value: "0"}
	case string:
		return simValue{Type: "text", Value: x}
	case []byte:
		return simValue{Type: "blob", Base64: base64.RawStdEncoding.EncodeToString(x)}
	default:
		return simValue{Type: "text", Value: fmt.Sprint(x)}
	}
}

func writeSimJSON(w http.ResponseWriter, status int, payload any) {
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(payload)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
