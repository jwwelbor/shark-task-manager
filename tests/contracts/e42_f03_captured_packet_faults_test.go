package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC001CapturedMalformedV3ReviewRoutesWithoutCredit(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"missing-angle", "early-stop", "single-reviewer", "absent-version", "zero-version", "unknown-version", "candidate-swap", "plan-swap"} {
		t.Run(fault, func(t *testing.T) {
			x := tc004NewLifecycle(t)
			provider := tc003PreApplyPacketFaultProvider(fault)
			require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(provider), 0700))
			dir, _ := tc003RunDisposableReview(t, x)
			state, exists, err := gaterun.LoadOperationState(dir)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
			require.Contains(t, string(x.f.shark("next", "B001")), `"development"`)
			_, exists, err = gaterun.ReadReviewCoverage(dir)
			require.NoError(t, err)
			require.False(t, exists, "invalid captured review cannot fund credit")
		})
	}
}

func tc003PreApplyPacketFaultProvider(fault string) string {
	setup := `assert root.resolve().is_relative_to(pathlib.Path(os.environ['TMPDIR']).resolve())
`
	var packet, report string
	switch fault {
	case "missing-angle":
		packet = "del angles['f']\n"
	case "absent-version":
		packet = "for angle in angles.values(): del angle['review_contract_version']\ndel decisions['review_contract_version']\n"
	case "zero-version", "unknown-version":
		version := "0"
		if fault == "unknown-version" {
			version = "99"
		}
		packet = "for angle in angles.values(): angle['review_contract_version']=" + version + "\ndecisions['review_contract_version']=" + version + "\n"
	case "candidate-swap":
		packet = "angles['a']['candidate_identity']={**identity,'commit':'a'*40}\n"
	case "plan-swap":
		packet = "decisions['candidate_identity']={**identity,'repair_plan_sha256':'a'*64}\n"
	case "early-stop":
		report = "report=report.replace(b'specialists_completed=6',b'specialists_completed=5',1)\n"
	case "single-reviewer":
		report = "report=report.replace(b'runner_mode=canonical-six-angle',b'runner_mode=adversarial-cli',1).replace(b'specialists_completed=6',b'specialists_completed=0',1)\n"
	}
	provider := strings.Replace(tc004Provider, "angle,decision=encode(angles),encode(decisions)", setup+packet+"angle,decision=encode(angles),encode(decisions)", 1)
	return strings.Replace(provider, "refs=[", report+"refs=[", 1)
}

func tc001ValidSingleReviewerProvider() string {
	return strings.Join([]string{
		"#!/usr/bin/env python3",
		"import hashlib,json,os,pathlib,subprocess,sys",
		"scope_p=os.environ['REVIEW_PARENT_CAPTURE_SCOPE']",
		"scope=json.loads(pathlib.Path(scope_p).read_bytes())",
		"tmp=pathlib.Path(os.environ['TMPDIR']); dec_p=tmp/'dec.json'; body_p=tmp/'body.md'; att_p=tmp/'att.json'; rep_p=pathlib.Path.cwd()/'.shark'/'report.md'",
		"(pathlib.Path.cwd()/'.shark').mkdir(exist_ok=True)",
		"id={'commit':scope['candidate_commit'],'tree':scope['candidate_tree'],'diff_sha256':scope['diff_sha256'],'repair_plan_sha256':scope['repair_plan_sha256']}",
		"dec={'review_contract_version':3,'candidate_identity':id,'reviewed_files':scope['changed_files'],'findings':[]}",
		"dec_p.write_text(json.dumps(dec)); outcome=os.environ.get('TC004_OUTCOME','fail')",
		"body='Scope: full manifest inspected carefully across callers. Findings: none in valid single-reviewer fallback. VERDICT: '+outcome.upper()+'\\n'",
		"body_p.write_text(body)",
		"psha=hashlib.sha256(json.dumps({'report':body,'decisions':dec},sort_keys=True,separators=(',',':'),ensure_ascii=False).encode('utf-8')).hexdigest()",
		"att_b=json.dumps([{'outcome':'accepted','cli':'claude','attempt_ref':'a1','worker_id':'w1','observed_provider':'anthropic','observed_model':'sonnet','requested_model':'sonnet','fallback_reason':'Workflow unavailable; alternate CLI used','evidence_ref':'a1.json','packet_sha256':psha}]).encode()",
		"att_p.write_bytes(att_b); asha=hashlib.sha256(att_b).hexdigest()",
		"r=subprocess.run([sys.executable,os.path.join(os.environ['DEEP_REVIEW_SKILL_DIR'],'scripts','adaptive_review.py'),'write-report',",
		"'--scope-file',scope_p,'--base-commit',scope['base_commit'],'--diff-path',scope['diff_path'],'--review-decisions',str(dec_p),'--body-file',str(body_p),",
		"'--review-output-path',str(rep_p),'--runner-mode','adversarial-cli','--specialists-completed','0','--consolidator-completed','true','--adversarial-model','claude',",
		"'--attempts-file',str(att_p),'--expected-attempts-sha256',asha,'--fallback-reason','Workflow unavailable; alternate CLI used','--verdict',outcome.upper(),'--project-root',scope['project_root'],'--source-root',os.environ['TC004_SOURCE']],capture_output=True,text=True)",
		"if r.returncode != 0: raise RuntimeError(r.stdout + ' | ' + r.stderr)",
		"h=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()",
		"refs=[{'kind':'bug_repair_plan','pointer':'docs/plan/bugs/B001.repair-plan.md','summary':'sha256:'+scope['repair_plan_sha256']},{'kind':'bug_review_baseline','pointer':scope['base_commit']}]",
		"for k,p in [('bug_review_scope',pathlib.Path(str(rep_p)+'.scope.json')),('bug_review_report',rep_p),('bug_review_decisions',pathlib.Path(str(rep_p)+'.decisions.json'))]:",
		"    refs.append({'kind':k,'pointer':str(p.relative_to(pathlib.Path.cwd())),'summary':'sha256:'+h(p)})",
		"env={'kind':'final','recommended_outcome':outcome,'evidence':refs,'gate_result':{'schema_version':1,'summary':'fallback'}}",
		"pathlib.Path(os.environ['TC004_RESULT']).write_text(json.dumps(env)); print(json.dumps(env))",
	}, "\n") + "\n"
}

func TestTC001CapturedValidSingleReviewerFallback(t *testing.T) {
	t.Parallel()
	x := tc004NewLifecycle(t)
	require.NoError(t, os.WriteFile(filepath.Join(x.tools, "codex"), []byte(tc001ValidSingleReviewerProvider()), 0o700))

	owned1 := t.TempDir()
	res1 := filepath.Join(owned1, "fail-fb.json")
	failCmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--db", x.f.dbPath, "--json")
	failCmd.Dir = x.f.project
	failCmd.Env = append(os.Environ(), "TMPDIR="+owned1, "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+res1, "TC004_OUTCOME=fail")
	failOut, failErr := failCmd.CombinedOutput()
	require.NoError(t, failErr, string(failOut))
	dir, _ := tc004FindCapture(t, x.f.project)
	_, covExists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.False(t, covExists, "single-reviewer fallback cannot emit six-angle coverage credit: %s", string(failOut))
	require.Contains(t, string(failOut), `"final_status": "development"`, string(failOut))
	require.Contains(t, string(x.f.shark("next", "B001")), `"development"`)

	x.f.shark("status", "resume", "B001", "--reason", "retry single-reviewer pass")
	x.develop(t, "fb-dev")
	owned2 := t.TempDir()
	res2 := filepath.Join(owned2, "pass-fb.json")
	passCmd := exec.Command(x.f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", x.paths, "--db", x.f.dbPath, "--json")
	passCmd.Dir = x.f.project
	passCmd.Env = append(os.Environ(), "TMPDIR="+owned2, "PATH="+x.tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+x.skill, "TC004_SOURCE="+x.f.project, "TC004_RESULT="+res2, "TC004_OUTCOME=pass")
	passOut, passErr := passCmd.CombinedOutput()
	require.NoError(t, passErr, string(passOut))
	require.Contains(t, string(passOut), `"final_status": "qa"`, string(passOut))
	require.Contains(t, string(x.f.shark("get", "B001")), `"status": "qa"`)
}
