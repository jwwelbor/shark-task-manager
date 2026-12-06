#!/usr/bin/env python3
"""Prepare the Rider bug-development result after its local file precheck."""
import argparse
import hashlib
import json
import os
import stat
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


def safe_diagnostic(value):
    pattern = r"(?i)api_key|system prompt|user prompt|assistant:|password\s*=|authorization\s*:|bearer(?:\s|:)"
    return re.sub(pattern, "[redacted]", value).strip()


def read_result(path):
    flags = os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW
    fd = os.open(path, flags)
    try:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError("result is not a regular file")
        with os.fdopen(fd, "rb", closefd=False) as stream:
            data = stream.read(256 * 1024 + 1)
        if len(data) > 256 * 1024:
            raise ValueError("result exceeds envelope limit")
        return data
    finally:
        os.close(fd)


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
            ["make", "check-file-length", "BASELINE=" + baseline, "CANDIDATE=WORKTREE"],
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
    count = "unknown"
    if tree != "unavailable":
        pattern = (r"^check-file-length failed baseline=" + re.escape(args.baseline)
                   + r" candidate_tree=" + re.escape(tree) + r" changed_files=([0-9]+)$")
        match = re.search(pattern, diagnostic, re.IGNORECASE | re.MULTILINE)
        if match:
            count = match.group(1)
    diagnostic = safe_diagnostic(diagnostic)
    summary = bounded(
        f"run_id={args.run_id} baseline={args.baseline} candidate_tree={tree} "
        f"outcome=fail changed_files={count} output={diagnostic}", 1000,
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
