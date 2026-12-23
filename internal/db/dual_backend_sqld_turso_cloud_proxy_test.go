//go:build sqld

package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type proxyPipelineReq struct {
	Baton    string         `json:"baton,omitempty"`
	Requests []proxyItemReq `json:"requests"`
}

type proxyItemReq struct {
	Type  string         `json:"type"`
	Stmt  *proxyStmtReq  `json:"stmt,omitempty"`
	Batch *proxyBatchReq `json:"batch,omitempty"`
}

type proxyStmtReq struct {
	SQL      string          `json:"sql"`
	WantRows bool            `json:"want_rows,omitempty"`
	Raw      json.RawMessage `json:"-"`
}

type proxyBatchReq struct {
	Steps []struct {
		Stmt struct {
			SQL string `json:"sql"`
		} `json:"stmt"`
	} `json:"steps"`
}

type tursoCloudProxy struct {
	upstreamURL string
	client      *http.Client
	mu          sync.Mutex
	inTx        map[string]bool
	server      *httptest.Server
}

func startEphemeralSQLDWithURL(t *testing.T) (*sql.DB, string) {
	t.Helper()
	bin := resolveSQLDBinary(t)
	port := reserveLoopbackPort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	baseURL := "http://" + addr
	dbPath := filepath.Join(t.TempDir(), "proxy-test.db")

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "--http-listen-addr", addr, "--db-path", dbPath)
	cmd.Env = isolatedSQLDEnv()
	logs := &safeLogBuffer{}
	cmd.Stdout = logs
	cmd.Stderr = logs

	require.NoError(t, cmd.Start())
	done := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	waitForSQLDHealth(t, baseURL, logs, done, &exitErr)

	sqlDB, err := sql.Open("libsql", baseURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, sqlDB.Ping())
	return sqlDB, baseURL
}

func startTursoCloudProxy(t *testing.T, upstreamURL string) *tursoCloudProxy {
	t.Helper()
	p := &tursoCloudProxy{
		upstreamURL: upstreamURL,
		client:      &http.Client{Timeout: 30 * time.Second},
		inTx:        make(map[string]bool),
	}
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.server.Close)
	return p
}

func (p *tursoCloudProxy) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v2/pipeline" || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawMap); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req proxyPipelineReq
	_ = json.Unmarshal(body, &req)
	wasNew := req.Baton == ""
	prevTx := false
	if !wasNew {
		p.mu.Lock()
		prevTx = p.inTx[req.Baton]
		delete(p.inTx, req.Baton)
		p.mu.Unlock()
	}
	nextBody := body
	if wasNew {
		nextBody = prependEnableFK(rawMap)
	}
	upResp, err := p.client.Post(p.upstreamURL+"/v2/pipeline", "application/json", bytes.NewReader(nextBody))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = upResp.Body.Close() }()
	respBytes, err := io.ReadAll(upResp.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if upResp.StatusCode == http.StatusOK {
		respBytes = p.rewritePipelineResp(respBytes, wasNew, prevTx, req.Requests)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(upResp.StatusCode)
	_, _ = w.Write(respBytes)
}

func prependEnableFK(rawMap map[string]json.RawMessage) []byte {
	var items []json.RawMessage
	_ = json.Unmarshal(rawMap["requests"], &items)
	enableFK := json.RawMessage(`{"type":"execute","stmt":{"sql":"PRAGMA foreign_keys = ON","want_rows":false}}`)
	updated := make([]json.RawMessage, 0, len(items)+1)
	updated = append(updated, enableFK)
	updated = append(updated, items...)
	rawMap["requests"], _ = json.Marshal(updated)
	b, _ := json.Marshal(rawMap)
	return b
}

func (p *tursoCloudProxy) rewritePipelineResp(respBytes []byte, wasNew, prevTx bool, reqs []proxyItemReq) []byte {
	var outMap map[string]json.RawMessage
	if err := json.Unmarshal(respBytes, &outMap); err != nil {
		return respBytes
	}
	var results []json.RawMessage
	_ = json.Unmarshal(outMap["results"], &results)
	if wasNew && len(results) > 0 {
		results = results[1:]
		outMap["results"], _ = json.Marshal(results)
	}
	var baton string
	_ = json.Unmarshal(outMap["baton"], &baton)
	stillOpen := nextTxState(prevTx, reqs, results)
	if baton != "" && !stillOpen {
		go p.closeUpstream(baton)
		delete(outMap, "baton")
	} else if baton != "" {
		p.mu.Lock()
		p.inTx[baton] = true
		p.mu.Unlock()
	}
	rewritten, err := json.Marshal(outMap)
	if err != nil {
		return respBytes
	}
	return rewritten
}

func nextTxState(inTx bool, reqs []proxyItemReq, results []json.RawMessage) bool {
	for i, item := range reqs {
		if i >= len(results) {
			break
		}
		if item.Type == "close" {
			return false
		}
		var r struct {
			Type     string `json:"type"`
			Response struct {
				Result struct {
					StepResults []json.RawMessage `json:"step_results"`
				} `json:"result"`
			} `json:"response"`
		}
		if json.Unmarshal(results[i], &r) != nil || r.Type != "ok" {
			continue
		}
		if item.Type == "execute" && item.Stmt != nil {
			inTx = applySQLTxKeyword(inTx, item.Stmt.SQL)
		} else if item.Type == "batch" && item.Batch != nil {
			inTx = applyBatchTxState(inTx, item.Batch, r.Response.Result.StepResults)
		}
	}
	return inTx
}

func applyBatchTxState(inTx bool, batch *proxyBatchReq, stepResults []json.RawMessage) bool {
	for j, step := range batch.Steps {
		if j >= len(stepResults) {
			break
		}
		trimmed := bytes.TrimSpace(stepResults[j])
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		inTx = applySQLTxKeyword(inTx, step.Stmt.SQL)
	}
	return inTx
}

func applySQLTxKeyword(inTx bool, rawSQL string) bool {
	upper := strings.ToUpper(strings.TrimSpace(rawSQL))
	switch {
	case strings.HasPrefix(upper, "BEGIN"):
		return true
	case strings.HasPrefix(upper, "COMMIT"), strings.HasPrefix(upper, "END"), strings.HasPrefix(upper, "ROLLBACK"):
		return false
	default:
		return inTx
	}
}

func (p *tursoCloudProxy) closeUpstream(baton string) {
	payload, _ := json.Marshal(map[string]any{
		"baton":    baton,
		"requests": []map[string]string{{"type": "close"}},
	})
	resp, err := p.client.Post(p.upstreamURL+"/v2/pipeline", "application/json", bytes.NewReader(payload))
	if err == nil {
		_ = resp.Body.Close()
	}
}

func TestSQLD_TursoCloudProxy_V36ToV37Parity(t *testing.T) {
	freshDB := startEphemeralSQLD(t)
	require.NoError(t, ApplySchemaAndMigrations(freshDB))
	freshEntries := readSQLiteMasterEntries(t, freshDB)

	rawSQLD, upstreamURL := startEphemeralSQLDWithURL(t)
	seedPopulatedV36Fixture(t, rawSQLD)
	proxy := startTursoCloudProxy(t, upstreamURL)

	drv := NewTursoDriver()
	require.NoError(t, drv.Connect(context.Background(), proxy.server.URL))
	t.Cleanup(func() { _ = drv.Close() })
	sqlDB, err := drv.GetSQLDB()
	require.NoError(t, err)

	applied, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err, "ApplySchemaIfNeeded must pass through Turso-Cloud proxy")
	assert.True(t, applied)

	upgradedEntries := readSQLiteMasterEntries(t, sqlDB)
	assertLegacyObjectsAbsent(t, upgradedEntries)
	assertMasterParity(t, freshEntries, upgradedEntries)
	assertIntegrityAndFKClean(t, sqlDB)

	appliedAgain, err := ApplySchemaIfNeeded(sqlDB)
	require.NoError(t, err)
	assert.False(t, appliedAgain)
}
