#!/usr/bin/env python3
"""Prepare the Rider bug-development result after its local file precheck."""
import argparse
import hashlib
import json
import os
import re
import subprocess
from pathlib import Path

CHECK = "go-file-length-500"
MARKER = " [output truncated]"
MAX_RESULT_BYTES = 256 * 1024
MAX_CHECK_BYTES = 4096
OBJECT_ID = re.compile(r"^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$")
SAFE_IDENTITY = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$")
CHECK_REASONS = {"passed", "file_length_exceeded", "baseline_mismatch", "invalid_input", "local_check_unavailable"}


def bounded(value, limit):
    encoded = value.encode("utf-8")
    if len(encoded) <= limit:
        return value.strip()
    prefix = encoded[: limit - len(MARKER)].decode("utf-8", "ignore")
    line_start = prefix.rfind("\n") + 1
    line = prefix[line_start:]
    if line and ("changed_path_hex=".startswith(line) or "violation_path_hex=".startswith(line)):
        prefix = prefix[:line_start]
    for key in ("changed_path_hex=", "violation_path_hex="):
        start = prefix.rfind(key)
        if start >= 0 and "\n" not in prefix[start:]:
            prefix = prefix[:start]
    return (prefix + MARKER).strip()


def read_result(path):
    try:
        completed = subprocess.run(
            ["shark", "admin", "review-read-artifact", os.path.abspath(path), str(MAX_RESULT_BYTES)],
            check=True, capture_output=True, timeout=30,
        )
    except (OSError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as error:
        raise ValueError("validated result could not be safely read") from error
    if len(completed.stdout) > MAX_RESULT_BYTES:
        raise ValueError("validated result exceeds envelope limit")
    return completed.stdout


def _empty_check(reason, baseline):
    return {
        "schema_version": 1,
        "baseline": baseline if OBJECT_ID.fullmatch(baseline or "") else "unavailable",
        "candidate_tree": "unavailable",
        "changed_files": None,
        "inventory_complete": False,
        "changed_paths_hex": [],
        "changed_paths_truncated": False,
        "passed": False,
        "reason": reason,
    }


def _decode_check_response(raw, expected_baseline):
    if len(raw) > MAX_CHECK_BYTES:
        raise ValueError("check response exceeds limit")
    value = json.loads(raw.decode("utf-8"))
    required = {
        "schema_version", "baseline", "candidate_tree", "changed_files",
        "inventory_complete", "changed_paths_hex", "changed_paths_truncated", "passed", "reason",
    }
    if not isinstance(value, dict) or not required.issubset(value) or set(value).difference(required | {"violation"}):
        raise ValueError("invalid check response shape")
    if not isinstance(value["schema_version"], int) or isinstance(value["schema_version"], bool) or value["schema_version"] != 1:
        raise ValueError("unsupported check response")
    if not isinstance(value["reason"], str) or value["reason"] not in CHECK_REASONS:
        raise ValueError("unsupported check response")
    baseline = value["baseline"]
    if not isinstance(baseline, str):
        raise ValueError("invalid check baseline")
    if baseline != "unavailable" and (not OBJECT_ID.fullmatch(baseline or "") or baseline.lower() != expected_baseline.lower()):
        raise ValueError("check response baseline mismatch")
    tree = value["candidate_tree"]
    if not isinstance(tree, str):
        raise ValueError("invalid candidate tree")
    if tree != "unavailable" and not OBJECT_ID.fullmatch(tree or ""):
        raise ValueError("invalid candidate tree")
    count = value["changed_files"]
    if count is not None and (not isinstance(count, int) or isinstance(count, bool) or count < 0):
        raise ValueError("invalid changed-file count")
    inventory_complete = value["inventory_complete"]
    if not isinstance(inventory_complete, bool) or inventory_complete != (count is not None):
        raise ValueError("inconsistent changed-file inventory")
    paths = value["changed_paths_hex"]
    if not isinstance(paths, list) or not isinstance(value["changed_paths_truncated"], bool):
        raise ValueError("invalid changed-path records")
    path_bytes = 0
    for path in paths:
        if not isinstance(path, str) or not re.fullmatch(r"(?:[0-9a-fA-F]{2})+", path):
            raise ValueError("invalid encoded changed path")
        path_bytes += len("changed_path_hex=\n") + len(path)
    if path_bytes > 512:
        raise ValueError("changed-path records exceed limit")
    passed = value["passed"]
    if not isinstance(passed, bool) or passed != (value["reason"] == "passed"):
        raise ValueError("inconsistent check outcome")
    violation = value.get("violation")
    if value["reason"] == "file_length_exceeded":
        if not isinstance(violation, dict) or set(violation) != {"baseline_lines", "candidate_lines", "limit", "path_hex", "path_truncated"}:
            raise ValueError("missing line-count evidence")
        counts = [violation[key] for key in ("baseline_lines", "candidate_lines", "limit")]
        if any(not isinstance(number, int) or isinstance(number, bool) or number < 0 for number in counts):
            raise ValueError("invalid line-count evidence")
        if violation["candidate_lines"] <= violation["limit"]:
            raise ValueError("invalid file-length violation")
        if not isinstance(violation["path_truncated"], bool):
            raise ValueError("invalid violating-path truncation flag")
        if violation["path_truncated"]:
            if violation["path_hex"] != "":
                raise ValueError("truncated violating path includes partial data")
        elif not isinstance(violation["path_hex"], str) or not re.fullmatch(r"(?:[0-9a-fA-F]{2})+", violation["path_hex"]):
            raise ValueError("invalid violating-path identity")
        if len(violation["path_hex"]) > 256:
            raise ValueError("violating path exceeds limit")
    elif violation is not None:
        raise ValueError("unexpected violation details")
    if passed and (tree == "unavailable" or not inventory_complete or baseline == "unavailable"):
        raise ValueError("passed check lacks verified identity")
    if baseline == "unavailable" and (passed or tree != "unavailable" or inventory_complete or paths):
        raise ValueError("unavailable baseline has inconsistent identity")
    return value


def reject_duplicate_keys(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON key: " + key)
        result[key] = value
    return result


def reject_non_json_constant(value):
    raise ValueError("invalid JSON constant: " + value)


def run_check(workdir, baseline):
    try:
        completed = subprocess.run(
            ["shark", "admin", "check-file-length-worktree", os.path.abspath(workdir), baseline, "--json"],
            check=True, capture_output=True, timeout=120,
        )
        result = _decode_check_response(completed.stdout, baseline)
    except (OSError, subprocess.CalledProcessError, subprocess.TimeoutExpired, ValueError, UnicodeError, json.JSONDecodeError):
        result = _empty_check("local_check_unavailable", baseline)
    return result["passed"], result


def failure(env, args, check):
    tree = check["candidate_tree"]
    count = "unknown" if check["changed_files"] is None else str(check["changed_files"])
    diagnostic_lines = ["reason=" + check["reason"]]
    violation = check.get("violation")
    if violation is not None:
        if violation["path_truncated"]:
            diagnostic_lines.append("violation_path_truncated=true")
        else:
            diagnostic_lines.append("violation_path_hex=" + violation["path_hex"].lower())
        diagnostic_lines.append(
            "line_counts=baseline:{},candidate:{},limit:{}".format(
                violation["baseline_lines"], violation["candidate_lines"], violation["limit"]
            )
        )
    diagnostic_lines.extend("changed_path_hex=" + path.lower() for path in check["changed_paths_hex"])
    if check["changed_paths_truncated"]:
        diagnostic_lines.append("changed_paths_truncated=true")
    diagnostic = "\n".join(diagnostic_lines)
    run_id = args.run_id if SAFE_IDENTITY.fullmatch(args.run_id or "") else "unavailable"
    entity = args.entity if SAFE_IDENTITY.fullmatch(args.entity or "") else "unavailable"
    baseline = check["baseline"]
    summary = bounded(
        f"run_id={run_id} check={CHECK} baseline={baseline} candidate_tree={tree} "
        f"outcome=fail changed_files={count} output={diagnostic}", 1000,
    )
    env["recommended_outcome"] = "fail"
    env["gate_result"] = {
        "schema_version": 1,
        "summary": bounded(
            f"run_id={run_id} check={CHECK} baseline={baseline} candidate_tree={tree} "
            f"outcome=fail changed_files={count} output={diagnostic}", 1000,
        ),
        "findings": [{
            "severity": "blocker", "class_key": "deterministic-precheck",
            "class_statement": "Changed Go source exceeds the Craft Rubric file-length limit or the check could not run.",
            "fingerprint": CHECK, "affected_ids": [entity],
            "evidence_pointers": [CHECK], "disposition": "open",
        }],
    }
    env["evidence"] = [ref for ref in env["evidence"] if ref.get("kind") == "bug_repair_plan"]
    env["evidence"].append({"kind": "deterministic_check", "pointer": CHECK, "summary": summary})
    return json.dumps(env, ensure_ascii=False).encode("utf-8")


def main():
    parser = argparse.ArgumentParser()
    for name in ("result", "output", "baseline", "workdir", "run-id", "entity", "expected-sha256"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    raw = read_result(args.result)
    if hashlib.sha256(raw).hexdigest() != args.expected_sha256:
        raise ValueError("validated result changed before pre-apply")
    env = json.loads(raw.decode("utf-8"), object_pairs_hook=reject_duplicate_keys, parse_constant=reject_non_json_constant)
    env["evidence"] = env.get("evidence") or []
    refs = [ref.get("pointer", "") for ref in env["evidence"] if ref.get("kind") == "bug_review_baseline"]
    valid = OBJECT_ID.fullmatch(args.baseline or "")
    if not valid or len(refs) != 1 or not isinstance(refs[0], str) or refs[0].lower() != args.baseline.lower():
        result = failure(env, args, _empty_check("baseline_mismatch", args.baseline))
    else:
        passed, check = run_check(args.workdir, args.baseline)
        result = raw if passed else failure(env, args, check)
    Path(args.output).write_bytes(result)


if __name__ == "__main__":
    main()
