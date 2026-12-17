package models

import "testing"

func TestContextData_Merge_CopiesNonEmptyBaseCommitOnly(t *testing.T) {
	cd := &ContextData{BaseCommit: "old"}
	cd.Merge(&ContextData{})
	if cd.BaseCommit != "old" {
		t.Fatalf("empty other.BaseCommit must not clear the stored value, got %q", cd.BaseCommit)
	}
	cd.Merge(&ContextData{BaseCommit: "new"})
	if cd.BaseCommit != "new" {
		t.Fatalf("non-empty other.BaseCommit must be copied, got %q", cd.BaseCommit)
	}
}

func TestBaseCommitFromContextJSON(t *testing.T) {
	raw := `{"base_commit":"abc","progress":{"current_step":"x"}}`
	for name, tc := range map[string]struct {
		in   *string
		want string
	}{
		"nil":       {nil, ""},
		"empty":     {new(string), ""},
		"stored":    {&raw, "abc"},
		"malformed": {strPtr("{"), ""},
	} {
		if got := BaseCommitFromContextJSON(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
