package projectdocs

import "testing"

func TestB119RootedReaderRejectsNilRoot(t *testing.T) {
	if _, err := ReadBoundedRoot(nil, "report.md", 1024); err == nil {
		t.Fatal("expected an error for a missing root")
	}
}
