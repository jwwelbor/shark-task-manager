"""Check the B110 r4 runtime witness inventory against uncached go test -json output."""

import collections
import json
import re
import sys


INTEGRATION = "runner/integration_test"
ENTITY_ROUTES = "TestB110_BackwardFailAcrossEntityServices"
SOURCE = "TestB110_RunLoop_UsesRefreshedRouteAndActualSource"


def witness(package, test, *clauses):
    return package, test, frozenset(clauses)


def task(test, *clauses):
    return witness(INTEGRATION, f"TestB110_{test}", *clauses)


def both_histories(clause):
    return f"{clause}.task", f"{clause}.entity", f"{clause}.entity-notes"


INVENTORY = {
    "01 explicit backward reason": [
        task("RunLoop_FailThenPass", *both_histories("continuation.history"), "task.production-notes"),
        *[
            task(f"TaskAggregateAudit/{branch}", "task.audit-result", "task.stored-status", "task.audit-ledger",
                 *both_histories("task.audit-history"), *notes)
            for branch, notes in (
                ("guarded_creator", ["task.single-note", "task.note-link", "task.note-content"]),
                ("unguarded_creator", ["task.single-note", "task.note-link", "task.note-content"]),
                ("guarded_production", ["task.no-creator"]),
                ("unguarded_production", ["task.no-creator"]),
            )
        ],
        task("TaskAggregateAuditFailureRollsBack", "task.audit-fails", "task.stored-status", "task.rollback"),
        task("TaskReasonPolicyOff", "task.stored-status", *both_histories("task.policy-off")),
        *[
            witness(INTEGRATION, f"{ENTITY_ROUTES}/{level}", "entity.backward-stop", "entity.backward-status",
                    "entity.backward-audit", "entity.backward-note-count", "entity.rejection-note")
            for level in ("feature", "epic")
        ],
    ],
    "02 shared-destination identity": [
        *[task(f"SharedBackwardDestination/{key}", "identity.guard-outcome", *both_histories("identity.history"))
          for key in ("fail", "revise")],
        *[witness("runner", f"TestB110_LegacyParserPreservation/{case}", "parser.no-transition")
          for case in ("malformed", "unknown_json")],
    ],
    "03 default holds": [
        *[
            witness("runner", f"TestB110_HoldUsesPinnedRouteAndWarning/{case}", "routing.options", "hold.warning")
            for case in ("missing", "decorated")
        ],
        witness("runner", "TestB110_HoldUsesPinnedRouteAndWarning/explicit_blocked", "routing.options", "hold.explicit-no-warning"),
        witness("runner", "TestB099_A3_NoBlockedRouteFailsClosed", "routing.no-transition"),
        *[
            task(f"RunLoop_DefaultHoldHasNoDurableNotes/{case}", "hold.state", "hold.metadata", "hold.no-durable-note",
                 *both_histories("hold.history"))
            for case in ("missing", "decorated")
        ],
        task("ExplicitBackwardBlocked", "blocked.explicit-outcome", *both_histories("blocked.history")),
        task("BackwardDefaultHoldDoesNotSynthesize", "hold.backward-options", "hold.backward-failed",
             "hold.backward-target", "hold.backward-no-notes", "task.stored-status", *both_histories("hold.backward-history")),
    ],
    "04 parser and fallback": [
        *[witness("runner", f"TestB099_A4_EmptyOutcomesKeepPassFirst/{case}", "routing.options") for case in ("nil", "empty")],
        *[
            witness("runner", f"TestB099_A2_BareLinesRoute/{case}", "routing.options")
            for case in ("repeated_equal_lines", "bare_line_before_final_JSON")
        ],
        *[
            witness("runner", f"TestB099_A2_UnknownOrConflictingLinesFail/{case}", "routing.no-transition")
            for case in ("pass_then_blocked", "blocked_then_pass", "empty_then_pass")
        ],
        *[
            witness("runner", f"TestB110_LegacyParserPreservation/{case}", "parser.no-transition")
            for case in ("malformed", "wrong_type", "blank_json", "blank_line", "unknown_json")
        ],
        *[
            witness("runner", f"TestB110_LegacyParserPreservation/{case}", "parser.example-holds", "routing.options")
            for case in ("prose_example", "fenced_example")
        ],
        *[
            task(f"RunLoop_FinalJSONOutcomeMatchesBareLine/{case}", "parser.metadata", *both_histories("parser.history"))
            for case in ("bare", "json_only", "prose_then_json")
        ],
    ],
    "05 shipped prompts and routing guard": [
        witness("templates", "TestE31F01_TC029_TaskPromptNamesOutcomeForHeldWork"),
        witness("templates", "TestTwelvePromptsInvokeProductCriticalPathGuardExactlyOnce"),
        witness("templates", "TestTwelvePromptsAddGuardAsPureAddition"),
        witness("templates", "TestTwelvePromptRendersGuardBlockContainsNoStatusOrCLIVerb"),
    ],
    "06 forward, automatic, cascade and dry run": [
        *[
            witness(INTEGRATION, f"{SOURCE}/{case}", "source.transition-target", "source.dispatch-metadata", result,
                    "task.stored-status", *both_histories("source.history"), "source.no-notes-or-ledger")
            for case, result in (
                ("backward_after_forward_snapshot", "source.success"), ("forward_after_backward_snapshot", "source.success"),
                ("forward_pass", "source.success"), ("guard_rejects_stale_dispatch_source", "source.failure"),
                ("already_at_target_with_stale_guard_metadata", "source.success"), ("direction_error", "source.failure"),
            )
        ],
        *[
            witness("runner", f"TestB110_AutomaticAndCascadeKeepTransitionMetadata/{action}", "auto.target", "auto.metadata")
            for action in ("advance_status", "cascade")
        ],
        task("RunLoop_DryRunHasNoDispatchOrTransition", "dry-run.result", "dry-run.calls", "task.stored-status", *both_histories("dry-run.history")),
        witness("runner", "TestRunController_DryRun"),
    ],
    "07 simple-service audit": [
        *[
            witness(INTEGRATION, f"{ENTITY_ROUTES}/{case}", "entity.backward-stop", "entity.backward-status",
                    "entity.backward-audit", "entity.history-notes", "entity.backward-note-count")
            for case in ("sprint", "sprint_missing_direction")
        ],
    ],
    "08 continuation, cancellation and replay": [
        task("RunLoop_FailThenPass", "continuation.terminal", "continuation.launches", "task.stored-status",
             "task.production-ledger", *both_histories("continuation.history")),
        task("RunLoop_RepeatedFailContinuesUntilCancelled", "continuation.cancel", "continuation.cancel-launches",
             "task.stored-status", *both_histories("continuation.cancel-history")),
        task("RunLoop_GuardedReplay", "continuation.replay-stop", "continuation.replay-launches", "continuation.replay-attempt"),
        *[task(f"RunLoop_GuardedReplay/{phase}", *both_histories("continuation.replay-history"),
               "continuation.replay-ledger", "task.stored-status", "task.single-note", "task.note-link", "task.note-content")
          for phase in ("pre", "post")],
    ],
    "09 dispatcher, model and checkout": [
        witness("runner", "TestB110_ParentAndCascadeChildDispatchInputs", "dispatch.parent", "dispatch.cascade-child",
                "dispatch.parent-explicit-pass", "dispatch.child-explicit-pass"),
        witness("runner", "TestB110_ResearchCheckoutForExplicitLegacyOutcome/resolved", "dispatch.research-options"),
        witness("runner", "TestB110_ResearchCheckoutForExplicitLegacyOutcome/outside_repository", "dispatch.research-root-error"),
        *[witness("runner", f"TestRunController_{test}") for test in ("DispatchInputConstruction", "DispatcherSelection_ExplicitProvider")],
        witness("runner", "TestB099_P7_ResearchEvidenceRoot"),
        witness("runner", "TestB099_P7_ResearchEvidenceRootFailure"),
    ],
    "10 manual reason, check order and trust boundary": [
        task("TaskManualReasonPolicy", "manual.explicit-reason", "manual.no-audit-side-effects",
             *both_histories("manual.rejected"), *both_histories("manual.accepted")),
        witness("services", "TestB110_SynthesisRequestNotDecodableFromJSON", "manual.json-field-unset", "manual.json-no-write"),
        *[
            witness("services", f"TestB096Preservation_Q7_{check}", "manual.order-no-write")
            for check in (
                "RouteBeforeEvidence", "EvidenceBeforeBackwardReason", "ForceReasonExcludesEvidenceAndBackwardReason/research_pass",
                "ForceReasonExcludesEvidenceAndBackwardReason/backward", "ForceReasonBeforeGuard",
                "BackwardReasonBeforeGuard", "GuardBeforeUpdate", "EvidenceBeforeUpdate",
            )
        ],
        *[
            witness("cli/commands", f"TestB091Advance_P6_P7_P8_Outcome/{case}", "manual.cli-reason")
            for case in ("folded", "mixed_case_key", "explicit_reason")
        ],
    ],
    "11 structured result separation": [
        witness("runner", "TestB110_StructuredFailKeepsGateProvenanceAndReplay", "structured.legacy-calls", "structured.admission",
                "structured.provenance", "structured.replay-calls", "structured.replay-notes"),
        witness("runner", "TestB110_InvalidStructuredEnvelopeDoesNotFallBack", "structured.legacy-calls",
                "structured.invalid-status", "structured.invalid-writes"),
        *[
            witness("gatepersist", f"TestBoundAdmission{case}")
            for case in (
                "RejectsOtherRunsTargetTransition", "AllowsItsOwnCrashAfterTransition",
                "ReplayAcceptsConfiguredTargetAlias", "ReplayAcceptsRecordedSourceAlias",
            )
        ],
    ],
    # Row 12 covers the committed plan, baseline and rework policy plus quality
    # and scratch safety. Those are checked by the commands in Assertion results.
}
PREFIX = "github.com/jwwelbor/shark-task-manager/internal/"


def read_observations(path):
    passed = set()
    observations = collections.defaultdict(collections.Counter)
    package_terminal = {}
    failures = []
    with open(path, encoding="utf-8") as stream:
        for line in stream:
            event = json.loads(line)
            package = event.get("Package", "").removeprefix(PREFIX)
            test = event.get("Test", "")
            action = event["Action"]
            if package:
                state = package_terminal.get(package)
                if not test and action == "start":
                    if state is not None:
                        failures.append(f"{package}: multiple package executions")
                    package_terminal[package] = "start"
                elif state != "start":
                    failures.append(f"{package}: event outside active package execution")
                elif not test and action in ("pass", "fail", "skip"):
                    package_terminal[package] = action
            if action in ("fail", "skip"):
                failures.append(f"{action}: {package} {test}")
            if action == "pass":
                passed.add((package, test))
            if action == "output":
                match = re.search(r"\bB110_WITNESS ([\w.-]+)\s*$", event.get("Output", ""))
                if match:
                    observations[package, test][match[1]] += 1
    return passed, observations, failures, package_terminal


def shipped_inventory(passed):
    suites = (
        ("runner", "TestB099_A8_ShippedStepsHoldRepliesWithoutBareLine", ("prompts.shipped-hold", "prompts.shipped-destination")),
        ("templates", "TestB099_A9_LegacyWorkerPromptsAskForTheOutcomeLine", ("prompts.outcome-line", "prompts.hold-warning")),
    )
    steps = [
        {test.removeprefix(suite + "/") for pkg, test in passed if pkg == package and test.startswith(suite + "/")}
        for package, suite, _ in suites
    ]
    expected = {"bug/research", "change/research", "epic/assessment", "epic/decomposition",
                "epic/design", "epic/integration_review", "epic/refinement", "epic/research",
                "feature/assessment", "feature/research", "feature/task_generation",
                "sprint/active", "sprint/closing", "sprint/planning", "task/development", "tech_debt/research"}
    if any(step_set != expected for step_set in steps):
        raise ValueError("A8 and A9 must each cover the pinned shipped-step inventory")
    return [
        witness(package, f"{suite}/{step}", *clauses)
        for package, suite, clauses in suites
        for step in sorted(steps[0])
    ]


def main(path):
    passed, observations, failures, package_terminal = read_observations(path)
    inventory = {row: entries.copy() for row, entries in INVENTORY.items()}
    inventory["05 shipped prompts and routing guard"].extend(shipped_inventory(passed))
    packages = {package for entries in inventory.values() for package, _, _ in entries}
    for package in sorted(packages):
        if package_terminal.get(package) != "pass":
            failures.append(f"{package}: no terminal package pass")
    for row, entries in inventory.items():
        start = len(failures)
        for package, test, clauses in entries:
            if (package, test) not in passed:
                failures.append(f"{row}: {package} {test}: no passing test")
                continue
            missing = sorted(clauses - observations[package, test].keys())
            if missing:
                failures.append(f"{row}: {package} {test}: missing assertions {', '.join(missing)}")
            counts = {}
            if test.startswith("TestB099_A8_ShippedStepsHoldRepliesWithoutBareLine/"):
                counts["prompts.shipped-hold"] = 2
                counts["prompts.shipped-destination"] = 2
            if test.startswith("TestB110_SharedBackwardDestination/"):
                counts["identity.guard-outcome"] = 24
            if test == "TestB110_StructuredFailKeepsGateProvenanceAndReplay":
                counts["structured.legacy-calls"] = 2
            if test == "TestB110_TaskManualReasonPolicy":
                counts["task.stored-status"] = 2
            for clause, minimum in counts.items():
                if observations[package, test][clause] < minimum:
                    failures.append(f"{row}: {package} {test}: {clause} needs {minimum} observations")
        print(f"{row}: {len(entries)} test cases, {len(failures) - start} missing or failed")
    for failure in failures:
        print(failure, file=sys.stderr)
    return int(bool(failures))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("Usage: check_b110_witnesses.py GO_TEST_JSONL")
    try:
        sys.exit(main(sys.argv[1]))
    except ValueError as exc:
        sys.exit(str(exc))
