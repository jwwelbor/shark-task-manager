#!/usr/bin/env python3
"""Prepare the Rider bug-development result after its local file precheck."""
import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path

CHECK = "go-file-length-500"
MARKER = " [output truncated]"


def bounded(value, limit):
    encoded = value.encode("utf-8")
    if len(encoded) <= limit:
        return value.strip()
    prefix = encoded[: limit - len(MARKER)].decode("utf-8", "ignore")
    line_start = prefix.rfind("\n") + 1
    line = prefix[line_start:]
    if line and "changed_path_hex=".startswith(line):
        prefix = prefix[:line_start]
    start = prefix.rfind("changed_path_hex=")
    if start >= 0 and "\n" not in prefix[start:]:
        prefix = prefix[:start]
    return (prefix + MARKER).strip()


def candidate_tree(diagnostic, baseline):
    pattern = r"^check-file-length failed baseline=([0-9a-fA-F]{40}|[0-9a-fA-F]{64}) candidate_tree=([0-9a-fA-F]{40}|[0-9a-fA-F]{64}) changed_files=[0-9]+$"
    for line in diagnostic.splitlines():
        match = re.fullmatch(pattern, line)
        if match and match.group(1).lower() == baseline.lower():
            return match.group(2).lower()
    return "unavailable"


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
        with subprocess.Popen(
            ["make", "check-file-length", "BASELINE=" + baseline],
            cwd=workdir, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        ) as process:
            collected = bytearray()
            truncated = False
            while chunk := process.stdout.read(8192):
                remaining = 4096 - len(collected)
                collected.extend(chunk[:remaining])
                truncated |= len(chunk) > remaining
            code = process.wait()
    except OSError as error:
        return False, "check unavailable: " + str(error)
    text = collected.decode("utf-8", "replace")
    if truncated:
        text = bounded(text + MARKER, 4096)
    return code == 0, bounded(text, 4096)


def failure(env, args, diagnostic, tree="unavailable"):
    summary = bounded(
        f"run_id={args.run_id} baseline={args.baseline} candidate_tree={tree} "
        f"outcome=fail output={diagnostic}", 1000,
    )
    env["recommended_outcome"] = "fail"
    env["gate_result"] = {
        "schema_version": 1,
        "summary": bounded("The baseline-relative Go file-length precheck failed; review dispatch is blocked. " + diagnostic, 1000),
        "findings": [{
            "severity": "blocker", "class_key": "deterministic-precheck",
            "class_statement": "Changed Go source exceeds the Craft Rubric file-length limit or the check could not run.",
            "fingerprint": CHECK, "affected_ids": [args.entity],
            "evidence_pointers": [CHECK], "disposition": "open",
        }],
    }
    env["evidence"] = [ref for ref in env.get("evidence", []) if ref.get("kind") == "bug_repair_plan"]
    env["evidence"].append({"kind": "deterministic_check", "pointer": CHECK, "summary": summary})
    return json.dumps(env, ensure_ascii=False).encode("utf-8")


def main():
    parser = argparse.ArgumentParser()
    for name in ("result", "output", "baseline", "workdir", "run-id", "entity", "expected-sha256"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    raw = Path(args.result).read_bytes()
    if hashlib.sha256(raw).hexdigest() != args.expected_sha256:
        raise ValueError("validated result changed before pre-apply")
    env = json.loads(raw.decode("utf-8"), object_pairs_hook=reject_duplicate_keys, parse_constant=reject_non_json_constant)
    refs = [ref.get("pointer", "") for ref in env.get("evidence", []) if ref.get("kind") == "bug_review_baseline"]
    valid = re.fullmatch(r"[0-9a-fA-F]{40}|[0-9a-fA-F]{64}", args.baseline)
    if not valid or len(refs) != 1 or refs[0].lower() != args.baseline.lower():
        diagnostic = f"baseline mismatch expected={args.baseline} observed={refs}"
        result = failure(env, args, diagnostic)
    else:
        passed, diagnostic = run_check(args.workdir, args.baseline)
        result = raw if passed else failure(env, args, diagnostic, candidate_tree(diagnostic, args.baseline))
    Path(args.output).write_bytes(result)


if __name__ == "__main__":
    main()
