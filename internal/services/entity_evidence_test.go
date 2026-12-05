package services

import "testing"

func TestResearchGateHelpersHandleNilService(t *testing.T) {
	if HasResearchGate(nil) {
		t.Fatal("HasResearchGate(nil) = true, want false")
	}
	if CanReadResearchAt(nil, "research") {
		t.Fatal("CanReadResearchAt(nil, research) = true, want false")
	}
}
