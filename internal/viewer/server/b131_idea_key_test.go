package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
)

const b131IdeaKey = "I-2026-12-28-01"

// seedB131Idea creates an idea with one history row, note and related document,
// so a 200 proves the entity was resolved rather than answered with a blank.
func seedB131Idea(t *testing.T, repoDB *repository.DB) {
	t.Helper()
	exec := func(query string, args ...any) int64 {
		res, err := repoDB.ExecContext(t.Context(), query, args...)
		require.NoError(t, err, query)
		id, err := res.LastInsertId()
		require.NoError(t, err)
		return id
	}
	ideaID := exec(`INSERT INTO ideas (key, title, created_date, status) VALUES (?, 'B131 idea', '2026-12-28', 'new')`, b131IdeaKey)
	exec(`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status) VALUES ('idea', ?, 'new', 'on_hold')`, ideaID)
	exec(`INSERT INTO entity_notes (entity_type, entity_id, note_type, content) VALUES ('idea', ?, 'comment', 'idea note')`, ideaID)
	docID := exec(`INSERT INTO documents (title, file_path) VALUES ('Idea doc', 'docs/idea.md')`)
	exec(`INSERT INTO entity_documents (entity_type, entity_id, document_id) VALUES ('idea', ?, ?)`, ideaID, docID)
}

// The entity view requests all four endpoints for the selected key; any non-200
// surfaces as a browser console error.
func TestB131_ViewerServesIdeaKeys(t *testing.T) {
	baseURL, _, repoDB, cleanup := startTestViewerServerWithDB(t, t.TempDir())
	defer cleanup()
	seedB131Idea(t, repoDB)

	found := map[string]string{
		"file":         "B131 idea",
		"history":      "on_hold",
		"notes":        "idea note",
		"related-docs": "docs/idea.md",
	}
	for endpoint, want := range found {
		for name, key := range map[string]string{"upper": b131IdeaKey, "lower": "i-2026-12-28-01"} {
			t.Run(endpoint+"/"+name, func(t *testing.T) {
				status, body := getB131(t, baseURL, endpoint, key)
				assert.Equal(t, http.StatusOK, status, body)
				assert.Contains(t, body, want)
			})
		}
	}
}

func TestB131_ViewerRejectsUnknownAndMalformedIdeaKeys(t *testing.T) {
	baseURL, _, repoDB, cleanup := startTestViewerServerWithDB(t, t.TempDir())
	defer cleanup()
	seedB131Idea(t, repoDB)

	cases := []struct {
		endpoint, key string
		status        int
	}{
		{"file", "I-2026-12-28-99", http.StatusOK},
		{"history", "I-2026-12-28-99", http.StatusNotFound},
		{"notes", "I-2026-12-28-99", http.StatusNotFound},
		{"related-docs", "I-2026-12-28-99", http.StatusNotFound},
		{"file", "I-2026-12-28", http.StatusBadRequest},
		{"history", "I-2026-12-28", http.StatusBadRequest},
		{"notes", "I-2026-12-28", http.StatusBadRequest},
		{"related-docs", "I-2026-12-28", http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.endpoint+"/"+tc.key, func(t *testing.T) {
			status, body := getB131(t, baseURL, tc.endpoint, tc.key)
			assert.Equal(t, tc.status, status, body)
			if tc.endpoint == "file" && tc.status == http.StatusOK {
				assert.Contains(t, body, `"exists":false`)
			}
		})
	}
}

func getB131(t *testing.T, baseURL, endpoint, key string) (int, string) {
	t.Helper()
	resp := doGET(t, baseURL+"/api/v1/viewer/"+endpoint+"/"+key)
	defer resp.Body.Close()
	var body json.RawMessage
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	return resp.StatusCode, string(body)
}
