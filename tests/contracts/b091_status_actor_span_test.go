package contracts

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A15 C4 (P12, P20, P33, P34, P41): which commands default the history actor.
func TestB091StatusC4Actor(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	env := []string{"SHARK_ACTOR=env-actor"}
	cases := []struct {
		name, want string
		env        []string
		command    func(key string) []string
	}{
		{"advance_agent_flag", "a1", env, func(k string) []string { return []string{"status", "advance", k, "--agent", "a1"} }},
		{"advance_env", "env-actor", env, func(k string) []string { return []string{"status", "advance", k} }},
		{"advance_default", "cli", nil, func(k string) []string { return []string{"status", "advance", k} }},
		{"set_agent_flag", "a1", env, func(k string) []string { return []string{"status", "set", k, "development", "--agent", "a1"} }},
		{"set_env", "env-actor", env, func(k string) []string { return []string{"status", "set", k, "development"} }},
		{"set_default", "cli", nil, func(k string) []string { return []string{"status", "set", k, "development"} }},
		{"task_next_status_has_no_actor", "", env, func(k string) []string { return []string{"task", "next-status", k} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := p.in(t)
			key := p.task()
			result := p.exec(tc.env, "", tc.command(key)...)
			require.Equal(t, 0, result.code, result.out)
			require.Equal(t, tc.want, p.lastHistory("task", key).By)
		})
	}
	features := []struct {
		verb, start string
		command     []string
	}{
		{"next-status", "draft", []string{"feature", "next-status", "E01-F01", "--status", "assessment"}},
		{"set-status", "assessment", []string{"feature", "set-status", "E01-F01", "research"}},
	}
	for _, tc := range features {
		t.Run("feature_"+tc.verb+"_has_no_actor", func(t *testing.T) {
			p := p.in(t)
			p.place("E01-F01", tc.start)
			before := len(p.history("feature", "E01-F01"))
			result := p.exec(env, "", tc.command...)
			require.Equal(t, 0, result.code, result.out)
			require.Len(t, p.history("feature", "E01-F01"), before+1)
			require.Empty(t, p.lastHistory("feature", "E01-F01").By)
		})
	}
}

// A15 C5 (P13): attributes of the shark.advance span.
func TestB091StatusC5Spans(t *testing.T) {
	p := newB091Project(t, b091Binary(t))
	noted, done := p.task(), p.task()
	p.ok("create", "note", noted, "needs work", "--type=rejection")
	p.place(done, "completed")
	p.config(map[string]any{"observability": map[string]any{
		"enabled": true, "tracing_enabled": true, "exporter": "file_jsonl",
	}})
	env := []string{"SHARK_ACTOR=span-actor"}

	t.Run("transition_with_outcome", func(t *testing.T) {
		attrs := b091AdvanceSpan(p.in(t), env, noted, "--outcome", "pass")
		require.Equal(t, map[string]any{
			"entity_key": noted, "entity_type": "task", "from_status": "draft", "to_status": "development",
			"actor": "span-actor", "forced": false, "had_rejection_note": true, "outcome": "pass",
		}, attrs)
	})
	t.Run("terminal", func(t *testing.T) {
		attrs := b091AdvanceSpan(p.in(t), env, done)
		require.Equal(t, "completed", attrs["from_status"])
		require.Equal(t, "completed", attrs["to_status"])
	})
	t.Run("no_transitions", func(t *testing.T) {
		p := p.in(t)
		p.inlineTaskWorkflow()
		stuck := p.task()
		p.place(stuck, "code_review")
		attrs := b091AdvanceSpan(p, env, stuck)
		require.Equal(t, "code_review", attrs["from_status"])
		require.Equal(t, "code_review", attrs["to_status"])
	})
}

// b091AdvanceSpan advances key and returns the attributes of the span that this
// invocation appended.
func b091AdvanceSpan(p *b091Project, env []string, key string, flags ...string) map[string]any {
	path := filepath.Join(p.dir, "shark-data", ".stats", "events.jsonl")
	require.NoError(p.t, os.RemoveAll(path))
	result := p.exec(env, "", append([]string{"status", "advance", key}, flags...)...)
	require.Equal(p.t, 0, result.code, result.out)
	file, err := os.Open(path)
	require.NoError(p.t, err)
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var record struct {
			SpanName string         `json:"span_name"`
			Attrs    map[string]any `json:"attrs"`
		}
		if json.Unmarshal(scanner.Bytes(), &record) == nil && record.SpanName == "shark.advance" {
			return record.Attrs
		}
	}
	require.NoError(p.t, scanner.Err())
	require.FailNow(p.t, "no shark.advance span", result.out)
	return nil
}
