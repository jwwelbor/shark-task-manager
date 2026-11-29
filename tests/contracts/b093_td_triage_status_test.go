package contracts

// B093 plan assertions A3 and A5: through the built binary, `td triage` reports
// the stored status, writes no status or history, and says so in its help.

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b093Stored is the persisted part of a tech-debt row that triage can reach.
type b093Stored struct {
	Status, Severity, Category, Effort string
}

func (p *b091Project) b093Row(key string) (row b093Stored) {
	p.t.Helper()
	require.NoError(p.t, p.database().QueryRow(
		`SELECT status, severity, category, COALESCE(effort_estimate,'') FROM tech_debts WHERE key = ?`, key,
	).Scan(&row.Status, &row.Severity, &row.Category, &row.Effort))
	return row
}

func (p *b091Project) b093HistoryRows() (rows int) {
	p.t.Helper()
	require.NoError(p.t, p.database().QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&rows))
	return rows
}

// b093Triage triages the item and returns the result with the row it expects.
func (p *b091Project) b093Triage(key, status string, fields b093Stored, extra ...string) (b091Result, b093Stored) {
	p.t.Helper()
	fields.Status = status
	args := []string{"td", "triage", key, "--severity=" + fields.Severity,
		"--category=" + fields.Category, "--effort-estimate=" + fields.Effort}
	return p.ok(append(args, extra...)...), fields
}

// b093Reports triages an item preset to status in text and JSON mode.
func (p *b091Project) b093Reports(status string) {
	p.t.Helper()
	key := p.create(b096Debt...)
	if p.status(key) != status {
		p.place(key, status)
	}
	rows := p.b093HistoryRows()

	text, want := p.b093Triage(key, status, b093Stored{Severity: "high", Category: "testing", Effort: "L"})
	assert.Contains(p.t, text.out, "(severity: high, category: testing, status: "+status+")")
	require.Equal(p.t, want, p.b093Row(key))

	asJSON, want := p.b093Triage(key, status,
		b093Stored{Severity: "low", Category: "architecture", Effort: "XL"}, "--json")
	assert.Equal(p.t, status, p.decode(asJSON)["status"])
	require.Equal(p.t, want, p.b093Row(key))
	require.Equal(p.t, rows, p.b093HistoryRows(), "triage writes no history")
}

// A3: every step of the shipped tech-debt workflow.
func TestB093A3TriageReportsStoredStatus(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	statuses := workflow.NewService(p.dir).ForLevel(workflow.LevelTechDebt).GetAllStatuses()
	require.Subset(t, statuses, []string{"identified", "research", "blocked"})
	for _, status := range statuses {
		t.Run(status, func(t *testing.T) { p.in(t).b093Reports(status) })
	}
}

// A3: research stays reachable through status advance, with history.
func TestB093A3AdvanceAfterTriageEntersResearch(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := p.create(b096Debt...)
	p.ok("td", "triage", key, "--severity=high")
	p.ok("status", "advance", key)
	require.Equal(t, "research", p.status(key))
	var from, to string
	require.NoError(t, p.database().QueryRow(`SELECT from_status, to_status FROM entity_history
		WHERE entity_type = 'tech_debt' AND entity_id = (SELECT id FROM tech_debts WHERE key = ?)
		ORDER BY id DESC LIMIT 1`, key).Scan(&from, &to))
	require.Equal(t, []string{"identified", "research"}, []string{from, to})
}

// A3: an item parked from identified, then triaged, resumes to identified.
func TestB093A3ParkedTriageResumesOrigin(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	key := p.create(b096Debt...)
	p.ok("status", "set", key, "blocked")
	p.ok("td", "triage", key, "--severity=low")
	require.Equal(t, "blocked", p.status(key))
	p.ok("status", "advance", key)
	require.Equal(t, "identified", p.status(key))
}

func TestB093A5TriageHelp(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	help := p.ok("td", "triage", "--help").out
	assert.Contains(t, help,
		"Triage does not change status. Use 'shark status advance <key>' to move the item through its workflow.")
	assert.NotContains(t, help, "Advances status")
	assert.NotContains(t, help, "triaged")
}
