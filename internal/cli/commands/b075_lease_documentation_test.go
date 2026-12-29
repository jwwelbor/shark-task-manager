package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readRepoContractDoc(t *testing.T, relativePath string) string {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	projectRoot := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "../../.."))
	content, err := os.ReadFile(filepath.Join(projectRoot, relativePath))
	if err != nil {
		t.Fatalf("read %s: %v", relativePath, err)
	}
	return string(content)
}

func assertDocMarkers(t *testing.T, docName, content, label string, markers []string) {
	t.Helper()
	for _, marker := range markers {
		if !strings.Contains(content, marker) {
			t.Errorf("%s omits %s %q", docName, label, marker)
		}
	}
}

// TestB075ExternalAdapterLeaseLifecycleContract prevents the external Rider
// loop from regressing to a one-shot claim followed by an unprotected
// --apply-result call. The parent owns the lease for the entire worker
// lifetime; the worker must never be asked to repair a lost lease itself.
func TestB075ExternalAdapterLeaseLifecycleContract(t *testing.T) {
	run := readRepoContractDoc(t, filepath.Join("skills", "shark-rider", "verbs", "run.md"))
	contract := readRepoContractDoc(t, filepath.Join("skills", "shark-rider", "context", "host-adapter-contract.md"))

	assertDocMarkers(t, "run.md", run, "B075 lease-lifecycle requirement", []string{
		"lease supervisor",
		"before spawning the worker",
		"TTL/3",
		"heartbeat failure",
		"stop the worker",
		"do not apply the result",
		"final heartbeat",
		"--apply-result",
	})
	assertDocMarkers(t, "host-adapter-contract.md", contract, "B075 ownership requirement", []string{
		"parent owns the lease",
		"same session",
		"If renewal fails",
		"never apply",
		"re-claim",
	})

	supervisor := strings.Index(run, "Before spawning the worker, start a parent-owned lease supervisor")
	spawn := strings.Index(run, "Spawn the host worker using")
	finalHeartbeat := strings.Index(run, "final heartbeat")
	applyResult := strings.Index(run, "--apply-result")
	if supervisor < 0 || spawn < 0 || supervisor > spawn {
		t.Errorf("run.md must start the lease supervisor before spawning the worker")
	}
	if finalHeartbeat < 0 || applyResult < 0 || finalHeartbeat > applyResult {
		t.Errorf("run.md must require a final heartbeat before --apply-result")
	}
}

// TestTC25_B075RiderRoutingLeaseContract verifies TC-25 / REQ-F-027 lease
// portability: claim/release commands pass --route and --outcome route_unavailable,
// document fallback_routes, and omit legacy $CLAUDE_SID and Codex fallback text.
func TestTC25_B075RiderRoutingLeaseContract(t *testing.T) {
	run := readRepoContractDoc(t, filepath.Join("skills", "shark-rider", "verbs", "run.md"))
	contract := readRepoContractDoc(t, filepath.Join("skills", "shark-rider", "context", "host-adapter-contract.md"))

	required := []string{"--route", "route_unavailable", "fallback_routes"}
	assertDocMarkers(t, "run.md", run, "TC-25 routing lease requirement", required)
	assertDocMarkers(t, "host-adapter-contract.md", contract, "TC-25 routing lease requirement", required)

	for _, forbidden := range []string{"$CLAUDE_SID", "Codex fallback"} {
		if strings.Contains(run, forbidden) || strings.Contains(contract, forbidden) {
			t.Errorf("edited Rider docs must not retain %q", forbidden)
		}
	}
}
