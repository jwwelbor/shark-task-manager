#!/usr/bin/env python3
"""Select and run the strongest available deep-review runner.

The script is deliberately independent of Claude Code/Codex APIs.  Host skills
use ``select`` for capability routing; ``run-cli`` is the bounded, read-only
out-of-band fallback and report writer. If the preferred alternate CLI cannot
complete the review, run-cli retries an installed comparable CLI.
"""

from __future__ import annotations

from collections import Counter
import argparse
import hashlib
import json
import os
import re
import selectors
import signal
import shlex
import shutil
import subprocess
from bounded_git import OutputLimitExceeded, run as run_bounded_git
import sys
import tempfile
import time
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path
from uuid import UUID

from review_diff import changed_paths, rename_sources, staging_commands, successor_delta
from source_inventory import source_inventory
from safe_review_io import MAX_ARTIFACT_BYTES, read_review_file
from review_status import filter_status, registered_worktrees, runtime_prefix, runtime_project, selection_overlaps_runtime, validate_index_flags


VERDICT_RE = re.compile(r"\bVERDICT\s*:?\s*\*{0,2}\s*:?\s*(PASS(?:-with-triage)?|FAIL)\b", re.I | re.ASCII)
MAX_REVIEW_OUTPUT_BYTES = 8 * 1024 * 1024


def _kill_reviewer_group(pid):
    try:
        os.killpg(pid, signal.SIGKILL)
    except ProcessLookupError:
        pass


def _read_reviewer_output(selector, events, buffers):
    exceeded = False
    for key, _ in events:
        chunk = os.read(key.fileobj.fileno(), 65536)
        if not chunk:
            selector.unregister(key.fileobj)
            continue
        buffer = buffers[key.fileobj]
        room = MAX_REVIEW_OUTPUT_BYTES - len(buffer)
        buffer.extend(chunk[:room])
        if len(chunk) > room:
            exceeded = True
    return exceeded


def _drain_reviewer(process, selector, buffers, deadline):
    exceeded = False
    timed_out = False
    kill_deadline = None
    while selector.get_map():
        now = time.monotonic()
        if kill_deadline is not None and now >= kill_deadline:
            break
        remaining = deadline - now
        if remaining <= 0:
            timed_out = True
            remaining = 5
        events = selector.select(min(remaining, 0.25))
        exceeded = _read_reviewer_output(selector, events, buffers) or exceeded
        if (exceeded or timed_out) and kill_deadline is None:
            _kill_reviewer_group(process.pid)
            kill_deadline = time.monotonic() + 5
    return exceeded, timed_out


def run_bounded_reviewer(argv, cwd, timeout):
    """Run an untrusted reviewer with bounded in-memory stdout/stderr."""
    if os.name == "nt":
        raise OSError("bounded reviewer process-tree cleanup is unavailable on Windows")
    process = subprocess.Popen(argv, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True)
    selector = selectors.DefaultSelector()
    buffers = {process.stdout: bytearray(), process.stderr: bytearray()}
    for stream in buffers:
        selector.register(stream, selectors.EVENT_READ)
    deadline = time.monotonic() + timeout
    try:
        exceeded, timed_out = _drain_reviewer(process, selector, buffers, deadline)
        try:
            process.wait(timeout=max(0, deadline - time.monotonic()))
        except subprocess.TimeoutExpired:
            timed_out = True
            _kill_reviewer_group(process.pid)
            process.wait()
        return subprocess.CompletedProcess(
            argv, 1 if exceeded or timed_out else process.returncode,
            bytes(buffers[process.stdout]),
            bytes(buffers[process.stderr]).decode("utf-8", errors="replace"),
        )
    finally:
        # Descendants may close both pipes while continuing to run.
        _kill_reviewer_group(process.pid)
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            pass
        selector.close()
        process.stdout.close()
        process.stderr.close()


@dataclass(frozen=True)
class Capabilities:
    workflow: bool
    agent_dispatch: bool
    codex: bool
    claude: bool


def _flag(value: bool | None, env_name: str) -> bool:
    if value is not None:
        return value
    return os.environ.get(env_name, "").lower() in {"1", "true", "yes", "on"}


def detect_capabilities(
    workflow: bool | None = None,
    agent_dispatch: bool | None = None,
    codex_command: str | None = None,
    claude_command: str | None = None,
) -> Capabilities:
    return Capabilities(
        workflow=_flag(workflow, "DEEP_REVIEW_WORKFLOW"),
        agent_dispatch=_flag(agent_dispatch, "DEEP_REVIEW_AGENT_DISPATCH"),
        codex=bool(codex_command or shutil.which("codex")),
        claude=bool(claude_command or shutil.which("claude")),
    )


def select_runner(caps: Capabilities, host: str | None = None) -> dict[str, object]:
    host = (host or os.environ.get("DEEP_REVIEW_HOST") or "unknown").lower()
    if caps.workflow:
        return {"runner_mode": "canonical-six-angle", "fallback_reason": None}
    if caps.agent_dispatch:
        return {"runner_mode": "dispatched-six-angle", "fallback_reason": "native Workflow unavailable"}

    alternate = "claude" if host == "codex" else "codex" if host == "claude" else None
    available = {"codex": caps.codex, "claude": caps.claude}
    if alternate and available[alternate]:
        return {
            "runner_mode": "adversarial-cli",
            "adversarial_model": alternate,
            "fallback_reason": "Workflow and agent dispatch unavailable",
        }
    if host in available and available[host]:
        return {
            "runner_mode": "adversarial-cli",
            "adversarial_model": host,
            "fallback_reason": (
                "preferred alternate CLI unavailable; using the host's "
                "comparable CLI"
            ),
        }
    for model in ("claude", "codex"):
        if available[model]:
            return {
                "runner_mode": "adversarial-cli",
                "adversarial_model": model,
                "fallback_reason": "host identity unknown; selected available alternate CLI",
            }
    return {
        "runner_mode": "incomplete",
        "adversarial_model": None,
        "fallback_reason": "no Workflow, agent dispatch, codex, or claude capability available",
    }


def cli_candidates(caps: Capabilities, host: str | None, preferred: str) -> list[str]:
    """Return preferred CLI followed by usable comparable fallbacks."""
    host_name = (host or os.environ.get("DEEP_REVIEW_HOST") or "unknown").lower()
    available = {"codex": caps.codex, "claude": caps.claude}
    candidates = [preferred]
    if host_name in available and available[host_name] and host_name not in candidates:
        candidates.append(host_name)
    for model in ("claude", "codex"):
        if available[model] and model not in candidates:
            candidates.append(model)
    return candidates


def valid_adversarial_output(text: str) -> bool:
    """Apply the same report contract to CLI and six-angle output."""
    verdict = VERDICT_RE.search(text)
    return bool(verdict and valid_review_report(text, verdict.group(1)))


def _cli_argv(model: str, override: str | None, prompt: str) -> list[str]:
    if override:
        return [*shlex.split(override), prompt]
    if model == "codex":
        return ["codex", "exec", "--sandbox", "read-only", "--skip-git-repo-check", "--json", prompt]
    return ["claude", "-p", prompt, "--permission-mode", "plan", "--output-format", "json"]


def _claude_attempt_receipt(output: str) -> tuple[str | None, dict[str, object]]:
    result = json.loads(output)
    if not isinstance(result, dict):
        raise ValueError("Claude result is not an object")
    worker_id = result.get("session_id")
    provider = result.get("provider")
    model = result.get("model")
    usage_by_model = result.get("modelUsage")
    if not (provider and model) and isinstance(usage_by_model, dict) and len(usage_by_model) == 1:
        # Claude Code 2.1.x reports the producing model and provider only under modelUsage.
        (usage_model, usage_entry), = usage_by_model.items()
        if isinstance(usage_entry, dict):
            model = model or usage_model
            provider = provider or usage_entry.get("provider")
    packet = result.get("result")
    receipt = {
        "worker_id": worker_id if isinstance(worker_id, str) and worker_id else None,
        "observed_provider": provider if isinstance(provider, str) and provider else None,
        "observed_model": model if isinstance(model, str) and model else None,
        "usage": result.get("usage"),
        "cost": result.get("total_cost_usd"),
        "disposition": "observed" if all(isinstance(value, str) and value for value in (worker_id, provider, model)) else "partial",
    }
    return (packet if isinstance(packet, str) else None), receipt


def _jsonl_records(path: Path, limit: int = MAX_REVIEW_OUTPUT_BYTES) -> list[dict[str, object]]:
    raw = read_review_file(path, limit).decode("utf-8")
    records = []
    for line in raw.splitlines():
        if not line.strip():
            continue
        value = json.loads(line)
        if not isinstance(value, dict):
            raise ValueError("Codex event or rollout record is not an object")
        records.append(value)
    return records


def _codex_attempt_receipt(events: Path, codex_home: Path) -> tuple[str | None, dict[str, object]]:
    """Bind a Codex CLI packet and accounting to the worker started by this invocation."""
    event_records = _jsonl_records(events)
    packet_items = [record.get("item", {}).get("text") for record in event_records
                    if record.get("type") == "item.completed" and isinstance(record.get("item"), dict)
                    and record["item"].get("type") == "agent_message"]
    packet = packet_items[0] if len(packet_items) == 1 and isinstance(packet_items[0], str) else None
    usage = next((record["usage"] for record in reversed(event_records) if "usage" in record), None)
    cost = next((record["cost"] for record in reversed(event_records) if "cost" in record), None)
    receipt: dict[str, object] = {
        "worker_id": None,
        "attempt_provider": None,
        "attempt_model": None,
        "observed_provider": None,
        "observed_model": None,
        "usage": usage,
        "cost": cost,
        "disposition": "unverified",
        "turn_id": None,
    }
    started = [record.get("thread_id") for record in event_records if record.get("type") == "thread.started"]
    if len(started) != 1 or not isinstance(started[0], str):
        return packet, receipt
    worker_id = started[0]
    try:
        valid_worker_id = str(UUID(worker_id)) == worker_id
    except ValueError:
        valid_worker_id = False
    if not valid_worker_id:
        return packet, receipt
    receipt["worker_id"] = worker_id
    if sum(record.get("type") == "turn.started" for record in event_records) != 1:
        return packet, receipt

    rollout_paths = list((codex_home / "sessions").rglob(f"rollout-*-{worker_id}.jsonl"))
    if len(rollout_paths) != 1:
        return packet, receipt
    rollout_records = _jsonl_records(rollout_paths[0])
    session_ids = [record.get("payload", {}).get("id") for record in rollout_records
                   if record.get("type") == "session_meta" and isinstance(record.get("payload"), dict)]
    if session_ids != [worker_id]:
        return packet, receipt

    turns = [record.get("payload") for record in rollout_records
             if record.get("type") == "turn_context" and isinstance(record.get("payload"), dict)]
    providers = {record.get("payload", {}).get("model_provider") for record in rollout_records
                 if record.get("type") == "session_meta" and isinstance(record.get("payload"), dict)}
    if len(providers) == 1 and all(providers):
        receipt["attempt_provider"] = next(iter(providers))
    if len(turns) == 1 and turns[0].get("model"):
        receipt["attempt_model"] = turns[0]["model"]
    completions = [record.get("payload", {}).get("turn_id") for record in rollout_records
                   if record.get("type") == "event_msg" and isinstance(record.get("payload"), dict)
                   and record["payload"].get("type") == "task_complete"]
    turn_id = completions[-1] if len(completions) == 1 else None
    producing = [turn for turn in turns if turn.get("turn_id") == turn_id] if turn_id else []
    completed_events = [record.get("turn_id") for record in event_records if record.get("type") == "turn.completed"]
    if completed_events and (len(completed_events) != 1 or completed_events[0] != turn_id):
        return packet, receipt
    receipt["turn_id"] = turn_id
    if len(providers) == 1 and all(providers) and len(producing) == 1 and producing[0].get("model"):
        receipt["observed_provider"] = next(iter(providers))
        receipt["observed_model"] = producing[0]["model"]
        receipt["disposition"] = "observed"
    return packet, receipt


def _scope_git(root, *args, env=None):
    return run_bounded_git(["git", "-c", "core.fsmonitor=false", "-C", str(root), *args],
                          env=env, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout


def _common_git_dir(root):
    value = Path(os.fsdecode(_scope_git(root, "rev-parse", "--git-common-dir")).strip())
    return (value if value.is_absolute() else Path(root) / value).resolve(strict=True)


def _validate_scope_manifest(scope, base_commit, diff_path, root):
    validate_index_flags(_scope_git(root, "ls-files", "-v", "-z"))
    candidate = _scope_git(root, "rev-parse", "HEAD").decode().strip()
    tree = _scope_git(root, "rev-parse", "HEAD^{tree}").decode().strip()
    status = _scope_git(root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
    runtime_project = scope.get("runtime_project", ".")
    if filter_status(status, runtime_prefix(runtime_project), registered_worktrees(root, runtime_project)):
        raise ValueError("candidate worktree is dirty")
    if candidate != scope["candidate_commit"] or tree != scope["candidate_tree"]:
        raise ValueError("candidate changed since scope capture")
    if base_commit != scope["base_commit"] or diff_path != scope["diff_path"]:
        raise ValueError("review arguments do not match captured scope")
    _scope_git(root, "merge-base", "--is-ancestor", base_commit, candidate)
    diff = _validate_scope_diff(scope, base_commit, diff_path, root, candidate)
    return candidate, tree, diff


def _validate_scope_diff(scope, base_commit, diff_path, root, candidate):
    diff = read_review_file(diff_path, 128 * 1024 * 1024)
    expected_diff = _scope_git(root, "diff", "--no-ext-diff", "--binary", base_commit, candidate)
    if diff != expected_diff or hashlib.sha256(diff).hexdigest() != scope["diff_sha256"]:
        raise ValueError("diff changed since scope capture")
    manifest = changed_paths(root, base_commit, candidate)
    if manifest != scope["changed_files"] or len(manifest) != scope["changed_file_count"]:
        raise ValueError("scope manifest does not match candidate")
    if "successor_delta" in scope:
        claimed = scope["successor_delta"]
        if not isinstance(claimed, dict):
            raise ValueError("successor delta does not match the frozen Git comparison")
        additional = claimed.get("additional_predecessors")
        extra_commits = None
        if additional is not None:
            if not isinstance(additional, list) or not additional or not all(isinstance(item, dict) for item in additional):
                raise ValueError("successor delta does not match the frozen Git comparison")
            extra_commits = [item.get("predecessor_commit") for item in additional]
        if successor_delta(root, base_commit, claimed.get("predecessor_commit"), candidate,
                           allow_siblings=bool(scope.get("source_snapshot")), additional_commits=extra_commits) != claimed:
            raise ValueError("successor delta does not match the frozen Git comparison")
    return diff


def _snapshot_marker(root, candidate):
    subject = _scope_git(root, "log", "-1", "--format=%s", candidate).decode().strip()
    marker_path = Path(os.fsdecode(_scope_git(root, "rev-parse", "--git-path", "shark-review-source.json")).strip())
    if not marker_path.is_absolute():
        marker_path = Path(root) / marker_path
    marker = json.loads(read_review_file(marker_path, 2 * 1024 * 1024).decode("utf-8")) if os.path.lexists(marker_path) else None
    return subject, marker


def _validate_snapshot_metadata(source, marker, root, candidate, tree, expected_runtime):
    source_keys = {"project_root", "source_root", "source_commit", "candidate_commit", "candidate_tree", "selected_paths", "selected_index_sha256", "source_inventory_sha256"}
    if not isinstance(source, dict) or set(source) not in (source_keys, source_keys | {"runtime_project"}):
        raise ValueError("invalid source snapshot fields")
    if source.get("runtime_project", ".") != expected_runtime:
        raise ValueError("snapshot Shark project location mismatch")
    if marker is None or marker != source:
        raise ValueError("isolated snapshot marker does not match source metadata")
    if Path(source["project_root"]).resolve() != Path(root).resolve():
        raise ValueError("snapshot project metadata mismatch")
    if source["candidate_commit"] != candidate or source["candidate_tree"] != tree:
        raise ValueError("source snapshot identity does not match candidate")
    if _common_git_dir(root) != _common_git_dir(source["source_root"]):
        raise ValueError("snapshot repository mismatch")


def _valid_snapshot_path(path):
    return isinstance(path, str) and bool(path) and not Path(path).is_absolute() and '..' not in Path(path).parts and path != '.'


def _snapshot_paths(source):
    paths = source["selected_paths"]
    if not isinstance(paths, list) or not paths or not all(_valid_snapshot_path(p) for p in paths):
        raise ValueError("invalid source snapshot paths")
    prefix = runtime_prefix(source.get("runtime_project", "."))
    worktrees = registered_worktrees(source["source_root"], source.get("runtime_project", "."))
    raw_paths = [p.encode("utf-8", errors="surrogateescape") for p in paths]
    if any(selection_overlaps_runtime(p, reserved) for p in raw_paths for reserved in [prefix, *worktrees]):
        raise ValueError("runtime artifacts cannot be selected as source")
    return [os.fsdecode(raw) for raw in raw_paths]


def _validate_snapshot_content(source, tree):
    root = source["source_root"]
    if _scope_git(root, "rev-parse", "HEAD").decode().strip() != source["source_commit"]:
        raise ValueError("source commit changed since capture")
    paths = _snapshot_paths(source)
    if source_inventory(root, source.get("runtime_project", ".")) != source["source_inventory_sha256"]:
        raise ValueError("source change inventory changed; reassess candidate scope")
    staged_diff = _scope_git(root, "--literal-pathspecs", "diff", "--no-ext-diff", "--cached", "--binary", source["source_commit"], "--", *paths)
    if hashlib.sha256(staged_diff).hexdigest() != source["selected_index_sha256"]:
        raise ValueError("source index changed since capture")
    with tempfile.TemporaryDirectory(prefix="review-verify-index-") as temp:
        env = dict(os.environ, GIT_INDEX_FILE=str(Path(temp) / "index"))
        _scope_git(root, "read-tree", source["source_commit"], env=env)
        commands, _ = staging_commands(root, paths, env)
        for command in commands:
            _scope_git(root, *command, env=env)
        if _scope_git(root, "write-tree", env=env).decode().strip() != tree:
            raise ValueError("source candidate changed since capture")


def _validate_scope_identity(scope):
    if not all(isinstance(scope.get(key), str) and re.fullmatch(r"(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})", scope[key]) for key in ("base_commit", "candidate_commit", "candidate_tree")):
        raise ValueError("invalid candidate identity")


def _validate_source_root(scope, reviewed_root, expected_source_root):
    source = scope.get("source_snapshot")
    claimed = source["source_root"] if source else reviewed_root
    if Path(claimed).resolve(strict=True) != Path(expected_source_root).resolve(strict=True):
        raise ValueError("review source root does not match trusted source")


def validate_scope(scope: dict[str, object], base_commit: str, diff_path: str, expected_root: str, expected_source_root: str, expected_shark_root: str | None = None, captured: dict | None = None, parent_capture: bool = False) -> dict[str, object]:
    """Validate the frozen manifest and candidate before accepting a review."""
    root = scope["project_root"]
    if Path(root).resolve(strict=True) != Path(expected_root).resolve(strict=True):
        raise ValueError("review execution root does not match captured scope")
    _validate_source_root(scope, root, expected_source_root)
    expected_runtime = runtime_project(expected_root, expected_shark_root or expected_root)
    if scope.get("runtime_project", ".") != expected_runtime:
        raise ValueError("review Shark project location mismatch")
    _validate_scope_identity(scope)
    candidate, tree, diff = _validate_scope_manifest(scope, base_commit, diff_path, root)
    source = scope.get("source_snapshot")
    subject, marker = _snapshot_marker(root, candidate)
    if (subject == "Shark isolated review snapshot v1" or marker) and not source:
        raise ValueError("isolated snapshot lacks source metadata")
    if source:
        _validate_snapshot_metadata(source, marker, root, candidate, tree, expected_runtime)
        if parent_capture:
            parents = _scope_git(root, "rev-list", "--parents", "-n", "1", candidate).decode().split()
            if parents != [candidate, source["source_commit"]]:
                raise ValueError("snapshot parent differs from captured source")
            try:
                _validate_snapshot_content(source, tree)
                drift = False
            except (OSError, ValueError, subprocess.CalledProcessError):
                drift = True
            if captured is not None:
                captured["source_drift"] = drift
        else:
            _validate_snapshot_content(source, tree)
    if captured is not None:
        captured["diff"] = diff
    return scope


def _parent_capture_matches(scope_bytes, scope):
    scope_path = os.environ.get("REVIEW_PARENT_CAPTURE_SCOPE")
    receipt_path = os.environ.get("REVIEW_PARENT_CAPTURE_RECEIPT")
    if not scope_path and not receipt_path:
        return False
    if not scope_path or not receipt_path:
        raise ValueError("parent capture binding is incomplete")
    if read_review_file(scope_path, 32 * 1024 * 1024) != scope_bytes:
        raise ValueError("parent capture scope differs")
    receipt = json.loads(read_review_file(receipt_path, 2 * 1024 * 1024))
    if not isinstance(receipt, dict) or not isinstance(receipt.get("run_id"), str) or not receipt["run_id"]:
        raise ValueError("parent capture receipt must be a JSON object with run_id")
    source = scope.get("source_snapshot") or {}
    expected = {"scope_digest": hashlib.sha256(scope_bytes).hexdigest(),
                "candidate_commit": scope.get("candidate_commit"), "candidate_tree": scope.get("candidate_tree"),
                "baseline": scope.get("base_commit"), "plan_digest": scope.get("repair_plan_sha256"),
                "candidate_root": scope.get("project_root"), "source_root": source.get("source_root"),
                "source_commit": source.get("source_commit")}
    if receipt.get("version") != 1 or any(receipt.get(key) != value for key, value in expected.items()):
        raise ValueError("parent capture receipt differs")
    return True


def bind_scope(metadata: dict[str, object], args: argparse.Namespace) -> str | None:
    metadata.pop("_scope", None)
    metadata.pop("_diff_bytes", None)
    try:
        if not args.scope_file:
            raise ValueError("captured scope is required")
        scope_bytes = read_review_file(args.scope_file, 32 * 1024 * 1024)
        scope = json.loads(scope_bytes.decode("utf-8"))
        captured = {}
        parent_capture = _parent_capture_matches(scope_bytes, scope)
        validate_scope(scope, args.base_commit, args.diff_path, args.project_root, args.source_root, args.shark_project_root, captured, parent_capture)
        if parent_capture:
            metadata["_parent_scope_bytes"] = scope_bytes
            metadata["source_drift"] = captured.get("source_drift", False)
    except (OSError, ValueError, KeyError, TypeError, json.JSONDecodeError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
        metadata["runner_mode"] = "incomplete"
        metadata["verdict"] = "INCOMPLETE"
        metadata["fallback_reason"] = f"scope validation failed: {exc}"
        return str(exc)
    for key in ("candidate_commit", "candidate_tree", "diff_sha256", "changed_files"):
        metadata[key] = scope[key]
    metadata["repair_plan_sha256"] = scope.get("repair_plan_sha256")
    metadata["_scope"] = scope
    metadata["_capture_sha256"] = hashlib.sha256(scope_bytes).hexdigest()
    metadata["_diff_bytes"] = captured["diff"]
    return None


def _review_identity(scope):
    expected = {"commit": scope["candidate_commit"], "tree": scope["candidate_tree"], "diff_sha256": scope["diff_sha256"]}
    if scope.get("repair_plan_sha256"):
        expected["repair_plan_sha256"] = scope["repair_plan_sha256"]
    return expected


def _matching_identity(identity, scope):
    return isinstance(identity, dict) and all(identity.get(key) == value for key, value in _review_identity(scope).items())


def _valid_finding(finding, fields):
    if not isinstance(finding, dict) or finding.get("severity") not in ("blocker", "non-blocker"):
        return False
    if type(finding.get("line")) is not int or finding["line"] < 1:
        return False
    if not all(isinstance(finding.get(key), str) and finding[key] for key in fields):
        return False
    return all(isinstance(finding.get(key), str) and finding[key].strip() for key in ("impact", "evidence"))


def _check_reviewed_files(files, changed_files):
    if not isinstance(files, list) or not isinstance(changed_files, list):
        raise ValueError("invalid reviewed_files declaration")
    for path in files:
        if not isinstance(path, str):
            raise ValueError("reviewed_files entries must be strings")
        if any(part in {"", ".", ".."} for part in path.split("/")) or "\x00" in path:
            raise ValueError(f"reviewed_files requires a repository-relative file path: {json.dumps(path)}")
        try:
            path.encode("utf-8", "surrogateescape")
        except UnicodeEncodeError as exc:
            raise ValueError(f"invalid Git filename in reviewed_files: {json.dumps(path)}") from exc
    missing = sorted(set(changed_files).difference(files))
    if missing:
        raise ValueError(f"incomplete reviewed_files coverage: {json.dumps(missing)}")


_CREDIT_DIGEST = re.compile(r"[0-9a-f]{64}")


def _check_carried_unit(unit, delta, manifest, changed):
    if not isinstance(unit, dict) or type(unit.get("version")) is not int or unit.get("version") not in (1, 2) or unit.get("obligation") != "file_local":
        raise ValueError("unsupported credit version or obligation")
    inputs = unit.get("inputs")
    if unit.get("dynamic_lookup") is not False or not isinstance(inputs, list):
        raise ValueError("a closed input list without dynamic lookup is required")
    if unit.get("predecessor_commit") != delta.get("predecessor_commit") or not unit.get("predecessor_run_id") or not _CREDIT_DIGEST.fullmatch(str(unit.get("predecessor_operation_digest"))):
        raise ValueError("predecessor identity does not match the captured successor delta")
    path = unit.get("path")
    if path not in manifest or path in changed:
        raise ValueError("path is outside the manifest or changed since the predecessor")
    if any(item in changed for item in inputs):
        raise ValueError("declared input changed since the predecessor")
    return path


def _bound_successor_root(scope):
    root = scope.get("project_root")
    if isinstance(root, str) and root:
        return root
    source = scope.get("source")
    if isinstance(source, dict):
        source_root = source.get("source_root")
        if isinstance(source_root, str) and source_root:
            return source_root
    return None


def _successor_renames(scope, delta, *, finding_cache=None):
    root = _bound_successor_root(scope)
    if root is None:
        return {}, None
    start_obj = delta.get("predecessor_tree") or delta.get("predecessor_commit")
    end_obj = scope.get("candidate_tree") or scope.get("candidate_commit")
    if not (isinstance(start_obj, str) and _FINDING_OID_RE.fullmatch(start_obj)
            and isinstance(end_obj, str) and _FINDING_OID_RE.fullmatch(end_obj)):
        return {}, "successor comparison identity is missing or invalid"
    key = ("successor_renames", str(root), start_obj, end_obj)
    if finding_cache is not None and key in finding_cache:
        return finding_cache[key]
    try:
        resolved = (rename_sources(root, start_obj, end_obj), None)
    except (OSError, subprocess.SubprocessError, OutputLimitExceeded, ValueError) as exc:
        resolved = ({}, f"unable to inspect successor rename history: {exc}")
    if finding_cache is not None:
        finding_cache[key] = resolved
    return resolved


def _resolve_successor_paths(scope, *, finding_cache=None):
    delta = scope.get("successor_delta")
    if not isinstance(delta, dict):
        return None, [], None
    entries = [delta]
    for item in delta.get("additional_predecessors") or []:
        if isinstance(item, dict):
            entries.append(item)
    seen, ordered = set(), []
    for item in entries:
        declared = [path for path in (item.get("changed_files") or []) if isinstance(path, str)]
        renames, rename_error = _successor_renames(scope, item, finding_cache=finding_cache)
        if rename_error is not None:
            return None, [], rename_error
        for path in [*declared, *(renames.get(p) for p in declared if renames.get(p))]:
            if path not in seen:
                seen.add(path)
                ordered.append(path)
    manifest = set(scope.get("changed_files") or [])
    extra = [path for path in ordered if path not in manifest]
    return ordered, extra, None


def _successor_changed_paths(scope, *, finding_cache=None):
    ordered, _, err = _resolve_successor_paths(scope, finding_cache=finding_cache)
    if err is not None:
        raise ValueError(err)
    return ordered or []


def _successor_only_paths(scope, *, finding_cache=None):
    _, extra, err = _resolve_successor_paths(scope, finding_cache=finding_cache)
    if err is not None:
        raise ValueError(err)
    return extra


def _check_angle_coverage(result, scope, *, finding_cache=None):
    """Full manifest plus successor-only obligations, or fresh plus carried units.

    The parent verifies receipts, tree entries and history at admission; this
    writer-side check keeps unverifiable shapes out of the saved packet.
    """
    changed_list, extra, err = _resolve_successor_paths(scope, finding_cache=finding_cache)
    if err is not None:
        raise ValueError(err)
    units = result.get("carried_units")
    if not units:
        _check_reviewed_files(result.get("reviewed_files"), [*scope["changed_files"], *extra])
        return
    delta = scope.get("successor_delta")
    if not isinstance(delta, dict) or not isinstance(units, list):
        raise ValueError("carried units require a captured successor delta")
    if result.get("cross_file_fresh") is not True:
        raise ValueError("carried units require a fresh cross-file inspection declaration")
    manifest, changed, carried = set(scope["changed_files"]), set(changed_list or []), []
    for unit in units:
        carried.append(_check_carried_unit(unit, delta, manifest, changed))
    if len(set(carried)) != len(carried):
        raise ValueError("carried unit is duplicated")
    _check_reviewed_files(result.get("reviewed_files"), [])
    fresh = set(result["reviewed_files"])
    if fresh.intersection(carried):
        raise ValueError("path is both fresh and carried")
    missing = sorted(set(manifest.difference(fresh).difference(carried)).union(p for p in extra if p not in fresh))
    if missing:
        raise ValueError(f"incomplete reviewed_files coverage: {json.dumps(missing)}")


def _angle_findings(name, result, scope, *, finding_cache=None):
    if not isinstance(result, dict) or result.get("review_contract_version") not in (2, 3):
        raise ValueError(f"angle {name} uses an unsupported review contract")
    identity = result.get("candidate_identity") if isinstance(result, dict) else None
    if not _matching_identity(identity, scope):
        raise ValueError(f"angle {name} has missing or mismatched candidate identity")
    findings = result.get("findings")
    try:
        _check_angle_coverage(result, scope, finding_cache=finding_cache)
    except ValueError as exc:
        raise ValueError(f"angle {name}: {exc}") from exc
    if not isinstance(findings, list):
        raise ValueError(f"angle {name} has malformed findings")
    for finding in findings:
        if not _valid_finding(finding, ("file", "rule", "summary", "diagnosis")):
            raise ValueError(f"angle {name} has malformed finding")
        if result["review_contract_version"] == 3:
            _validate_finding_scope(finding)
    if result["review_contract_version"] == 3 and findings:
        try:
            _resolve_finding_paths(findings, scope, finding_cache=finding_cache)
        except ValueError as exc:
            raise ValueError(f"angle {name}: {exc}") from exc
    return findings


def _unique_review_members(pairs):
    result, seen = {}, set()
    for key, value in pairs:
        folded = key.casefold()
        if folded in seen:
            raise ValueError(f"duplicate review JSON member {key!r}")
        seen.add(folded)
        result[key] = value
    return result


def _load_review_packet(data):
    return json.loads(data, object_pairs_hook=_unique_review_members)


def inspect_angle_packets(data, scope, *, finding_cache=None):
    """Count independently validated packets, retaining reasons for every gap."""
    packets = _load_review_packet(data.decode("utf-8"))
    if not isinstance(packets, dict):
        raise ValueError("expected an object keyed by specialist a through f")
    if finding_cache is None:
        finding_cache = {}
    findings, errors = [], []
    completed = 0
    for name in "abcdef":
        try:
            findings.extend(dict(finding, origin=name) for finding in _angle_findings(name, packets.get(name), scope, finding_cache=finding_cache))
            completed += 1
        except ValueError as exc:
            errors.append(str(exc))
    if set(packets).difference("abcdef"):
        errors.append("unexpected specialist identity")
    versions = {packet.get("review_contract_version") for packet in packets.values() if isinstance(packet, dict)}
    if len(versions) > 1:
        errors.append("angle review contract versions differ")
    return findings, completed, errors


def _validate_finding_scope(finding):
    if not isinstance(finding, dict) or not isinstance(finding.get("related_files"), list):
        raise ValueError("related_files must be an explicit array")
    _check_reviewed_files([finding.get("file"), *finding["related_files"]], [])
    if len(set(finding["related_files"])) != len(finding["related_files"]):
        raise ValueError("related_files contains duplicate paths")


_FINDING_OID_RE = re.compile(r"(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})")


def _finding_scope_trees(scope):
    candidate_tree = scope.get("candidate_tree")
    base_commit = scope.get("base_commit")
    if not isinstance(candidate_tree, str) or not _FINDING_OID_RE.fullmatch(candidate_tree):
        raise ValueError("invalid candidate identity for finding scope")
    trees = [candidate_tree]
    if base_commit is not None:
        if not isinstance(base_commit, str) or not _FINDING_OID_RE.fullmatch(base_commit):
            raise ValueError("invalid candidate identity for finding scope")
        if base_commit not in trees:
            trees.append(base_commit)
    delta = scope.get("successor_delta")
    if delta is not None:
        if not isinstance(delta, dict):
            raise ValueError("invalid candidate identity for finding scope")
        for entry in [delta, *(delta.get("additional_predecessors") or [])]:
            if not isinstance(entry, dict):
                raise ValueError("invalid candidate identity for finding scope")
            pred = entry.get("predecessor_tree") or entry.get("predecessor_commit")
            if not isinstance(pred, str) or not _FINDING_OID_RE.fullmatch(pred):
                raise ValueError("invalid candidate identity for finding scope")
            if pred not in trees:
                trees.append(pred)
    return trees


def _ls_tree_paths(root, tree_ish, finding_cache=None):
    key = (str(root), tree_ish)
    if finding_cache is not None and key in finding_cache:
        return finding_cache[key]
    cmd = ["git", "-c", "core.fsmonitor=false", "-C", str(root), "ls-tree", "-rz", "--full-tree", tree_ish]
    try:
        out = run_bounded_git(cmd, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout
    except (OSError, ValueError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
        raise ValueError(f"unable to resolve finding paths in {tree_ish}") from exc
    entries = set()
    for record in out.split(b"\x00"):
        if not record:
            continue
        _, sep, path_bytes = record.partition(b"\t")
        if not sep or not path_bytes:
            raise ValueError(f"invalid git tree entry in {tree_ish}")
        entries.add(path_bytes.decode("utf-8", "surrogateescape"))
    if finding_cache is not None:
        finding_cache[key] = entries
    return entries


def _resolve_finding_paths(findings, scope, *, finding_cache=None):
    unique = sorted({path for finding in findings for path in (finding["file"], *finding["related_files"])})
    if not unique:
        return
    root = scope.get("project_root")
    if root is None:
        return
    if finding_cache is None:
        finding_cache = {}
    unresolved = unique
    for tree_ish in _finding_scope_trees(scope):
        if not unresolved:
            return
        present = _ls_tree_paths(root, tree_ish, finding_cache=finding_cache)
        unresolved = [path for path in unresolved if path not in present]
    if unresolved:
        raise ValueError(f"finding path {json.dumps(unresolved[0])} does not resolve in bound Git scope")


def _valid_site(item):
    return isinstance(item, dict) and isinstance(item.get("file"), str) and bool(item["file"]) and all(
        isinstance(item.get(key), int) and not isinstance(item.get(key), bool) and item[key] > 0 for key in ("start_line", "end_line")
    ) and item["start_line"] <= item["end_line"] and isinstance(item.get("observation"), str) and bool(item["observation"].strip())


def check_discoveries(decisions, packets, scope):
    """Every causal site first found at consolidation needs a fresh inspection.

    The responsible angle must have inspected the exact path and range on the
    frozen tree, the runner (not the packet's own claim) must have dispatched
    that angle, and the reconsolidated decision must carry the observation that
    reply delivered.
    """
    discoveries = decisions.get("discoveries")
    if discoveries is None:
        return
    if not isinstance(discoveries, list) or not isinstance(packets, dict):
        raise ValueError("consolidation discoveries are malformed")
    for item in discoveries:
        if not _valid_site(item) or item.get("angle") not in tuple("abcdef"):
            raise ValueError("consolidation discovery is malformed")
        angle = item["angle"]
        label = f"{item['file']}:{item['start_line']}-{item['end_line']}"
        inspections = (packets.get(angle) or {}).get("site_inspections")
        matched = [
            probe for probe in inspections or []
            if isinstance(probe, dict) and _valid_site(probe)
            and (probe["file"], probe["start_line"], probe["end_line"]) == (item["file"], item["start_line"], item["end_line"])
            and probe.get("tree") == scope.get("candidate_tree")
            and probe.get("assigned_angle") == angle and probe.get("responder_angle") == angle
        ]
        if not matched:
            raise ValueError(f"discovered site {label} lacks a fresh inspection by responsible angle {angle} on the frozen tree")
        if not any(probe["observation"] == item["observation"] for probe in matched):
            raise ValueError(f"reconsolidation for {label} does not carry angle {angle}'s follow-up observation")


def _finding_key(finding):
    return tuple(finding[key] for key in ("file", "line", "rule", "summary", "diagnosis"))


def _validate_decision(finding, verdict):
    if not _valid_finding(finding, ("file", "rule", "summary", "diagnosis", "disposition", "reason")):
        raise ValueError("malformed review decision")
    if not finding["disposition"].strip() or not finding["reason"].strip():
        raise ValueError("review decision requires a disposition and reason")
    if finding["severity"] == "nit" and finding["disposition"] != "report-only":
        raise ValueError("nit disposition must be report-only")
    if verdict.upper().startswith("PASS") and finding["severity"] == "blocker" and finding["disposition"] != "refuted":
        raise ValueError("passing review contains an unresolved blocker")
    if verdict.upper() == "PASS" and finding["disposition"] != "refuted":
        raise ValueError("clean pass contains an undispositioned finding")
    if finding["severity"] == "blocker" and finding["disposition"] == "refuted" and re.search(r"\bnot\s+refuted\b", finding["reason"], re.I):
        raise ValueError("refutation reason contradicts its disposition")


SPECIALIST_ORIGINS = tuple("abcdef")


def _index_decisions(findings, verdict, cli):
    indexed, ids = {}, set()
    for decision in findings:
        _validate_decision(decision, verdict)
        origin = decision.get("origin", "")
        allowed = ("", "single-reviewer") if cli else ("", "consolidator", *SPECIALIST_ORIGINS)
        if origin not in allowed:
            raise ValueError(f"invalid review decision origin {origin!r}")
        member = decision.get("finding_id")
        if origin in SPECIALIST_ORIGINS and (not isinstance(member, str) or not member.strip()):
            raise ValueError(f"angle {origin} decision requires a finding_id")
        if member is not None:
            if not isinstance(member, str) or not member.strip() or member in ids:
                raise ValueError(f"invalid or duplicate review finding_id {member!r}")
            ids.add(member)
        site = _finding_key(decision)
        key = (site, origin, decision["evidence"] if origin in SPECIALIST_ORIGINS else "")
        if key in indexed:
            raise ValueError(f"duplicate review decision for {origin or 'finding'} at {site[0]!r}:{site[1]}")
        indexed[key] = decision
    return indexed


def _check_raw_findings(raw_findings, by_key, verdict, version=2):
    counts = Counter(_finding_key(finding) for finding in raw_findings)
    remaining = by_key.copy()
    for finding in raw_findings:
        site = _finding_key(finding)
        origin = finding.get("origin", "")
        decision = remaining.pop((site, origin, finding["evidence"]), None)
        if decision is None and counts[site] == 1:
            decision = remaining.pop((site, "", ""), None)
        if decision is None or decision["evidence"] != finding["evidence"]:
            raise ValueError(f"angle {origin} raw finding has no explicit disposition matching its observation at {site[0]!r}:{site[1]}")
        if version == 3 and set(finding["related_files"]) != set(decision["related_files"]):
            raise ValueError("raw and consolidated finding scope differ")
        if verdict.upper().startswith("PASS") and finding["severity"] == "blocker" and not _resolved_raw_blocker(decision, verdict):
            raise ValueError("raw blocker has no refutation or justified downgrade")
    for (site, origin, _), decision in remaining.items():
        if not origin and counts[site]:
            raise ValueError(f"ambiguous extra decision at {site[0]!r}:{site[1]}")
        if origin in SPECIALIST_ORIGINS:
            raise ValueError(f"angle {origin} has no raw observation for {decision['finding_id']} at {site[0]!r}:{site[1]}")


def _resolved_raw_blocker(decision, verdict):
    if decision["severity"] == "blocker":
        return decision["disposition"] == "refuted"
    return verdict.upper() == "PASS-WITH-TRIAGE" and decision["disposition"] != "refuted"


def validate_review_decisions(decisions: object, scope: dict[str, object], raw_findings: list[dict[str, object]], verdict: str, *, require_reviewed_files: bool = False, finding_cache=None) -> None:
    """Bind explicit dispositions to the candidate and every reported blocker."""
    if not isinstance(decisions, dict) or not isinstance(decisions.get("candidate_identity"), dict):
        raise ValueError("review decisions require candidate identity")
    if decisions.get("review_contract_version") not in (2, 3):
        raise ValueError("review decisions require impact-based contract version 2 or 3")
    if not _matching_identity(decisions["candidate_identity"], scope):
        raise ValueError("review decisions identify a different candidate or plan")
    if require_reviewed_files:
        _, extra, err = _resolve_successor_paths(scope, finding_cache=finding_cache)
        if err is not None:
            raise ValueError(err)
        _check_reviewed_files(decisions.get("reviewed_files"), [*scope["changed_files"], *extra])
    elif "reviewed_files" in decisions:
        _check_reviewed_files(decisions.get("reviewed_files"), scope["changed_files"])
    findings = decisions.get("findings")
    if not isinstance(findings, list):
        raise ValueError("review decisions require a findings array")
    version = decisions["review_contract_version"]
    if version == 3:
        all_findings = [*findings, *raw_findings]
        for finding in all_findings:
            _validate_finding_scope(finding)
        if all_findings:
            _resolve_finding_paths(all_findings, scope, finding_cache=finding_cache)
    by_key = _index_decisions(findings, verdict, require_reviewed_files)
    _check_raw_findings(raw_findings, by_key, verdict, version)
    if verdict.upper() == "PASS-WITH-TRIAGE" and not any(
        f["disposition"] not in {"excluded", "refuted"} for f in findings
    ):
        raise ValueError("PASS-with-triage requires an actionable finding or a report-only withdrawal")


FINDING_DETAIL_RE = re.compile(r"^FINDING_DETAIL:[ \t]*INCOMPLETE (?:VALIDATION|PRODUCT BEHAVIOR)[ \t]*\|[ \t]*(F-[1-9][0-9]*)[ \t]*\|[ \t]*(blocker|non-blocker|nit)[ \t]*\|[ \t]*([a-z0-9_-]+)[ \t]*$", re.I | re.M | re.ASCII)


def _report_finding_markers(body: str):
    return FINDING_DETAIL_RE.findall(body.replace("\r\n", "\n"))


def _status_safe_body(body: str) -> bool:
    if re.search(r"\b(?:current|this|the[ \t]+current)[ \t]+(?:review|report|assessment|inspection)[ \t]+(?:(?:is|was|did|has|remains)[ \t]+)*(?:(?:still[ \t]+)?unfinished|not[ \t]+(?:yet[ \t]+)?(?:finish|finished|complete|completed)|failed[ \t]+to[ \t]+finish|only[ \t]+partially[ \t]+complete|did_not_finish)\b", body, re.I | re.ASCII):
        return False
    lines = body.replace("\r\n", "\n").split("\n")
    historic = re.compile(r"HISTORICAL_REVIEW_STATUS:[ \t]*DID_NOT_FINISH[ \t]*", re.I | re.ASCII)
    current = re.compile(r"CURRENT_REVIEW_STATUS:[ \t]*COMPLETE[ \t]*", re.I | re.ASCII)
    finding = FINDING_DETAIL_RE
    current_fields = [line for line in lines if re.search(r"\bCURRENT_REVIEW_STATUS\b", line, re.I | re.ASCII)]
    if current_fields and (len(current_fields) != 1 or not current.fullmatch(current_fields[0])):
        return False
    special = [i for i, line in enumerate(lines) if historic.fullmatch(line) or finding.fullmatch(line)]
    if special and (len(current_fields) != 1 or any(line.strip() and not (historic.fullmatch(line) or finding.fullmatch(line)) for line in lines[special[0]:])):
        return False
    if sum(bool(historic.fullmatch(line)) for line in lines) > 1:
        return False
    return all(not re.search(r"\bINCOMPLETE\b", line, re.I | re.ASCII) or bool(finding.fullmatch(line)) for line in lines)


def valid_review_report(body: str, verdict: str) -> bool:
    """Reject empty, diagnostic, contradictory or structurally incomplete reports."""
    if len(body.strip()) < 80 or not _status_safe_body(body):
        return False
    if verdict.upper() == "PASS" and _report_finding_markers(body):
        return False
    if verdict.upper().startswith("PASS"):
        normalized = body.lower().replace("no blockers remain", "").replace("no unresolved blockers", "")
        if re.search(r"\bnot\s+refuted\b|\bblockers?\s+remain\b|\bunresolved\s+blockers?\b", normalized, re.ASCII):
            return False
    verdicts = re.findall(r"\bVERDICT\s*:?\s*\*{0,2}\s*:?\s*(PASS(?:-with-triage)?|FAIL)\b", body, re.I | re.ASCII)
    if not verdicts or any(v.upper() != verdict.upper() for v in verdicts):
        return False
    return bool(re.search(r"\b(scope|coverage)\b", body, re.I | re.ASCII) and
                re.search(r"\b(findings|defects)\b", body, re.I | re.ASCII))


def valid_passing_report(body: str, verdict: str) -> bool:
    return verdict.upper().startswith("PASS") and valid_review_report(body, verdict)


def _display(metadata, key, fallback):
    return metadata.get(key) or fallback


def _report_header(metadata: dict[str, object], branch: str = "unknown") -> str:
    requested = metadata.get("requested_model")
    fields = [
        f"**Generated:** {metadata['generated']} · **Tool:** `/deep-review` ({metadata['runner_mode']}) · **Branch:** `{branch}`",
        f"**Runner metadata:** `runner_mode={metadata['runner_mode']}` `specialists_completed={metadata['specialists_completed']}` `consolidator_completed={metadata['consolidator_completed']}`",
        f"**Adversarial model:** `{_display(metadata, 'adversarial_model', 'none')}` · **Fallback reason:** {_display(metadata, 'fallback_reason', 'none')}",
        f"**Base commit:** `{metadata['base_commit']}` · **Diff:** `{metadata['diff_path']}`",
        f"**Candidate:** `{metadata.get('candidate_commit', 'unknown')}` · **Tree:** `{metadata.get('candidate_tree', 'unknown')}` · **Diff SHA-256:** `{metadata.get('diff_sha256', 'unknown')}`",
        f"**Repair plan SHA-256:** `{_display(metadata, 'repair_plan_sha256', 'not-applicable')}`",
        f"**Changed files:** {json.dumps(metadata.get('changed_files', 'unknown'), ensure_ascii=True)}",
        f"**Retained scope:** `{_display(metadata, 'retained_scope', 'unavailable')}` · **Angle results:** `{_display(metadata, 'retained_angles', 'unavailable')}`",
        f"**Retained scope SHA-256:** `{_display(metadata, 'scope_sha256', 'unavailable')}`",
        f"**Review decisions:** `{_display(metadata, 'retained_decisions', 'unavailable')}`",
        f"**Review decisions SHA-256:** `{_display(metadata, 'decisions_sha256', 'unavailable')}` · **Angle results SHA-256:** `{_display(metadata, 'angles_sha256', 'unavailable')}`",
        f"**Review contract:** `{metadata.get('review_contract_version', 2)}`",
        f"**CLI attempt records:** `{_display(metadata, 'retained_attempts', 'unavailable')}` · **SHA-256:** `{_display(metadata, 'attempts_sha256', 'unavailable')}`",
        f"**Requested model:** `{requested if requested is not None else 'unknown'}` · **Verified effective model:** `{_display(metadata, 'effective_model', 'unknown')}` · **Verified effective route:** `{_display(metadata, 'effective_provider', 'unknown')}/{_display(metadata, 'effective_model', 'unknown')}`",
        f"**Verdict:** {metadata['verdict']}",
    ]
    if "source_drift" in metadata:
        fields.insert(-1, f"**Source drift since frozen capture:** {'yes' if metadata['source_drift'] else 'no'}")
    if metadata.get("material_impacts_sha256") and metadata.get("material_dispositions_sha256"):
        fields.insert(-1, f"**Expected material impacts SHA-256:** `{metadata['material_impacts_sha256']}` · **Material dispositions SHA-256:** `{metadata['material_dispositions_sha256']}`")
    return "# Overall Code Review\n\n" + "\n".join(fields) + "\n\n---\n\n"


def _incomplete_report_body(reason: str) -> str:
    return (
        "CURRENT_REVIEW_STATUS: INCOMPLETE\n"
        "Scope: the submitted review was not accepted as a complete candidate-bound review.\n"
        "Findings: no findings from this attempt are accepted as current review findings.\n"
        f"Reason: {reason}\n"
        "VERDICT: INCOMPLETE"
    )


def _write_new_bytes(path, data):
    if len(data) > MAX_ARTIFACT_BYTES:
        raise ValueError("retained review artifact exceeds size limit")
    with path.open("xb") as output:
        output.write(data)


def _incomplete_report_body(reason: str) -> str:
    return (
        "CURRENT_REVIEW_STATUS: INCOMPLETE\n"
        "Scope: the submitted review was not accepted as a complete candidate-bound review.\n"
        "Findings: no findings from this attempt are accepted as current review findings.\n"
        f"Reason: {reason}\n"
        "VERDICT: INCOMPLETE"
    )


def persist_report(path: Path, body: str, metadata: dict[str, object], branch: str = "unknown") -> None:
    if metadata["verdict"] == "INCOMPLETE":
        metadata["consolidator_completed"] = False
    path.parent.mkdir(parents=True, exist_ok=True)
    if metadata["verdict"] == "INCOMPLETE":
        metadata["consolidator_completed"] = False
    # Reserve the report first: exclusive creation also rejects a final symlink.
    # A partial write stays visible for diagnosis and cannot replace old evidence.
    with path.open("x", encoding="utf-8") as report:
        metadata.pop("_capture_sha256", None)
        decisions = metadata.pop("_decisions", None)
        if decisions is not None:
            retained_decisions = Path(str(path) + ".decisions.json")
            data = (json.dumps(decisions, indent=2) + "\n").encode("utf-8")
            _write_new_bytes(retained_decisions, data)
            metadata["retained_decisions"] = str(retained_decisions.resolve())
            metadata["decisions_sha256"] = hashlib.sha256(data).hexdigest()
        angle_bytes = metadata.pop("_angle_bytes", None)
        if angle_bytes is not None:
            retained_angles = Path(str(path) + ".angles.json")
            data = angle_bytes
            _write_new_bytes(retained_angles, data)
            metadata["retained_angles"] = str(retained_angles.resolve())
            metadata["angles_sha256"] = hashlib.sha256(data).hexdigest()
        if metadata.pop("_retain_exact_body", False):
            retained_body = Path(str(path) + ".body.txt")
            _write_new_bytes(retained_body, body.encode("utf-8"))
            metadata["retained_body"] = str(retained_body.resolve())
        attempts = metadata.get("attempts")
        if attempts is not None:
            retained_attempts = Path(str(path) + ".attempts.json")
            data = metadata.pop("_attempt_bytes", None)
            if data is None:
                data = (json.dumps(attempts, indent=2, ensure_ascii=True) + "\n").encode("utf-8")
            _write_new_bytes(retained_attempts, data)
            metadata["retained_attempts"] = str(retained_attempts.resolve())
            metadata["attempts_sha256"] = hashlib.sha256(data).hexdigest()
        for key, suffix, field in (("_material_impacts", ".material-impacts.json", "material_impacts"), ("_material_dispositions", ".material-dispositions.json", "material_dispositions")):
            material = metadata.pop(key, None)
            if material is not None:
                retained_material = Path(str(path) + suffix)
                _write_new_bytes(retained_material, material)
                metadata["retained_" + field] = str(retained_material.resolve())
                metadata[field + "_sha256"] = hashlib.sha256(material).hexdigest()
        scope = metadata.pop("_scope", None)
        if scope is not None:
            retained = dict(scope)
            retained_diff = Path(str(path) + ".diff")
            _write_new_bytes(retained_diff, metadata.pop("_diff_bytes"))
            retained["diff_path"] = str(retained_diff.resolve())
            retained_scope = Path(str(path) + ".scope.json")
            data = metadata.pop("_parent_scope_bytes", None)
            if data is None:
                data = (json.dumps(retained, indent=2) + "\n").encode("utf-8")
            _write_new_bytes(retained_scope, data)
            metadata["retained_scope"] = str(retained_scope.resolve())
            metadata["scope_sha256"] = hashlib.sha256(data).hexdigest()
        content = _report_header(metadata, branch) + body.rstrip() + "\n"
        if len(content.encode("utf-8")) > MAX_ARTIFACT_BYTES:
            raise ValueError("retained review report exceeds size limit")
        report.write(content)


def _cli_prompt(args, scope, capture_sha256):
    prompt = read_review_file(args.prompt_file, 2 * 1024 * 1024).decode("utf-8")
    reference = {"path": str(Path(args.scope_file).resolve()), "sha256": capture_sha256}
    prompt += "\nFROZEN_SCOPE_REFERENCE: " + json.dumps(reference) + "\n"
    prompt += "Read this capture and verify its SHA-256 before inspecting the candidate. "
    prompt += "Its ordered changed_files JSON array (plus any successor_delta.changed_files, additional_predecessors[].changed_files, and rename-source paths outside changed_files, including restored or deleted predecessor paths) gives the exact required Git paths. "
    extra_paths = _successor_only_paths(scope) if isinstance(scope.get("successor_delta"), dict) else []
    if extra_paths:
        prompt += "\nSUCCESSOR_ONLY_PATHS: " + json.dumps(extra_paths) + "\n"
    prompt += "Preserve literal filenames, including escaped newlines and Git filename bytes. "
    prompt += "If the reference cannot be verified, report an incomplete inspection. "
    prompt += "\nReturn ONLY one JSON object with report (the complete Markdown report) and decisions (an object with candidate_identity, reviewed_files and findings). "
    prompt += "decisions.reviewed_files must list every frozen changed file you actually opened or inspected; do not infer paths from the manifest. "
    prompt += "Set review_contract_version to 2. Each finding must have file, positive integer line, severity (blocker or non-blocker), rule, summary, diagnosis, impact naming the affected user/caller, behavior, invariant, documented standard or maintenance operation and its consequence, evidence, disposition and a nonempty reason. Omit preference-only findings. "
    prompt += "Preserve requested/effective model metadata and any existing cost/accounting metadata unchanged. "
    prompt += "Use disposition refuted only for a blocker conclusively disproved. Use an empty findings array only when none were found. "
    prompt += "When a report uses a FINDING_DETAIL footer, its F-number must be the matching retained decision's finding_id, and its severity and disposition must match. "
    return prompt + "The exact candidate_identity is: " + json.dumps(_review_identity(scope))


def _require_finding_decision(body, decisions):
    matches = _report_finding_markers(body)
    if len({match[0] for match in matches}) != len(matches):
        raise ValueError("report finding IDs must be unique")
    for finding_id, severity, disposition in matches:
        related = [f for f in decisions["findings"] if f.get("finding_id") == finding_id]
        if len(related) != 1 or related[0].get("severity") != severity.lower() or related[0].get("disposition") != disposition.lower() or disposition.lower() == "refuted":
            raise ValueError("report finding requires its matching retained decision")


def _packet_sha256(report, decisions):
    packet = json.dumps({"report": report, "decisions": decisions}, sort_keys=True,
                        separators=(",", ":"), ensure_ascii=False)
    return hashlib.sha256(packet.encode("utf-8", errors="surrogatepass")).hexdigest()


def _parse_cli_packet(output, scope):
    packet = _load_review_packet(output.strip())
    if not isinstance(packet, dict):
        raise ValueError("review packet must be an object")
    report, decisions = packet["report"], packet["decisions"]
    if not isinstance(report, str) or not valid_adversarial_output(report):
        raise ValueError("malformed report")
    verdict = VERDICT_RE.search(report).group(1).upper()
    validate_review_decisions(decisions, scope, [], verdict, require_reviewed_files=True)
    _require_finding_decision(report, decisions)
    if not valid_review_report(report, verdict):
        raise ValueError("incomplete or contradictory report")
    return report, decisions


def _try_cli_candidates(args, candidates, prompt, scope):
    failures = []
    attempts = []
    for model in candidates:
        override = args.claude_command if model == "claude" else args.codex_command
        argv = _cli_argv(model, override, prompt)
        attempt = {
            "attempt": len(attempts) + 1,
            "attempt_ref": f"deep-review-cli:{len(attempts) + 1}",
            "cli": model,
            "executable": argv[0],
            "exit_status": None,
            "outcome": "launch_failed",
            "failure_reason": None,
            "worker_id": None,
            "observed_provider": None,
            "observed_model": None,
            "usage": None,
            "cost": None,
        }
        attempts.append(attempt)
        try:
            completed = run_bounded_reviewer(argv, args.project_root, args.timeout)
        except (OSError, subprocess.TimeoutExpired) as exc:
            attempt["failure_reason"] = type(exc).__name__
            failures.append(f"{model}: {type(exc).__name__}: {exc}")
            continue
        attempt["exit_status"] = completed.returncode
        raw_stdout = completed.stdout
        if isinstance(raw_stdout, bytes):
            try:
                output = raw_stdout.decode("utf-8")
            except UnicodeDecodeError as exc:
                attempt["outcome"] = "invalid_packet"
                attempt["failure_reason"] = type(exc).__name__
                failures.append(f"{model}: invalid structured review: {exc}")
                continue
        else:
            output = raw_stdout or ""
        if model == "codex" and not override:
            try:
                codex_home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
                with tempfile.TemporaryDirectory(prefix="shark-review-codex-events-") as event_dir:
                    event_path = Path(event_dir) / "events.jsonl"
                    event_path.write_text(output, encoding="utf-8")
                    packet_output, receipt = _codex_attempt_receipt(event_path, codex_home)
                output = packet_output or ""
                attempt.update(receipt)
                if receipt.get("worker_id"):
                    attempt["evidence_ref"] = f"codex-rollout:{receipt['worker_id']}"
            except (OSError, ValueError, UnicodeError, json.JSONDecodeError) as exc:
                attempt["receipt_error"] = type(exc).__name__
        elif model == "claude" and not override:
            try:
                output, receipt = _claude_attempt_receipt(output)
                attempt.update(receipt)
                if receipt.get("worker_id"):
                    attempt["evidence_ref"] = f"claude-session:{receipt['worker_id']}"
            except (ValueError, TypeError, json.JSONDecodeError) as exc:
                attempt["receipt_error"] = type(exc).__name__
        if completed.returncode != 0:
            attempt["outcome"] = "nonzero_exit"
            attempt["failure_reason"] = f"non-zero exit status {completed.returncode}"
            failures.append(f"{model}: non-zero exit status {completed.returncode}")
            continue
        if model == "codex" and not override and attempt.get("disposition") != "observed":
            attempt["outcome"] = "unverified_identity"
            attempt["failure_reason"] = "Codex worker identity was not correlated to this invocation"
            failures.append(f"{model}: worker identity was unverified")
            continue
        try:
            output, decisions = _parse_cli_packet(output, scope)
            attempt["packet_sha256"] = _packet_sha256(output, decisions)
            attempt["requested_model"] = args.requested_model
            attempt["outcome"] = "accepted"
            attempt["failure_reason"] = None
            effective = args.effective_model if model == candidates[0] else args.fallback_effective_model
            return output, decisions, model, effective, failures, attempts
        except (json.JSONDecodeError, KeyError, TypeError, ValueError, AttributeError) as exc:
            attempt["outcome"] = "invalid_packet"
            attempt["failure_reason"] = type(exc).__name__
            failures.append(f"{model}: invalid structured review: {exc}")
    return "", None, None, None, failures, attempts


def run_cli(args: argparse.Namespace) -> int:
    caps = detect_capabilities(
        args.workflow_available,
        args.agent_dispatch_available,
        args.codex_command,
        args.claude_command,
    )
    choice = select_runner(caps, args.host)
    now = datetime.now(timezone.utc).isoformat()
    base = {
        "review_contract_version": 2,
        "generated": now,
        "runner_mode": choice["runner_mode"],
        "specialists_completed": 0,
        "consolidator_completed": False,
        "adversarial_model": choice.get("adversarial_model"),
        "fallback_reason": choice.get("fallback_reason"),
        "base_commit": args.base_commit,
        "diff_path": args.diff_path,
        "verdict": "INCOMPLETE",
    }
    base["requested_model"] = args.requested_model
    # The CLI name and caller-supplied model label do not attest the model that
    # produced a particular review packet.
    base["effective_model"] = None
    scope_error = bind_scope(base, args)
    if scope_error:
        base["consolidator_completed"] = False
        persist_report(Path(args.review_output_path), _incomplete_report_body(scope_error), base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2
    if choice["runner_mode"] != "adversarial-cli":
        body = _incomplete_report_body("no out-of-band automated reviewer was available; manual review is diagnostic only")
        persist_report(Path(args.review_output_path), body, base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2

    scope = base["_scope"]
    preferred = str(choice["adversarial_model"])
    candidates = cli_candidates(caps, args.host, preferred)
    try:
        prompt = _cli_prompt(args, scope, base["_capture_sha256"])
    except (OSError, ValueError, UnicodeError) as exc:
        base["runner_mode"] = "incomplete"
        base["fallback_reason"] = f"review prompt unavailable: {exc}"
        persist_report(Path(args.review_output_path), _incomplete_report_body(base["fallback_reason"]), base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2
    output, selected_decisions, selected_model, verified_model, failures, attempts = _try_cli_candidates(args, candidates, prompt, scope)
    base["attempts"] = attempts

    if not output:
        base["runner_mode"] = "incomplete"
        base["verdict"] = "INCOMPLETE"
        base["adversarial_model"] = None
        base["fallback_reason"] = "; ".join(
            [str(choice["fallback_reason"]), *failures]
        )
        body = _incomplete_report_body("alternate-model CLI did not produce a complete review")
        persist_report(Path(args.review_output_path), body, base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2

    accepted_attempt = next((attempt for attempt in attempts if attempt.get("outcome") == "accepted"), None)
    if args.require_verified_identity and (not accepted_attempt or any(
        not isinstance(accepted_attempt.get(key), str) or not accepted_attempt[key].strip()
        for key in ("worker_id", "observed_provider", "observed_model", "evidence_ref")
    )):
        base["runner_mode"] = "incomplete"
        base["fallback_reason"] = "accepted CLI result lacks a correlated worker identity"
        body = "## Review status\n\n**INCOMPLETE** — " + base["fallback_reason"] + "."
        persist_report(Path(args.review_output_path), body, base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2

    verdict = VERDICT_RE.search(output).group(1).upper()
    if failures:
        base["fallback_reason"] = "; ".join(
            [str(choice["fallback_reason"]), *failures, f"using {selected_model} CLI"]
        )
    base.update(
        {
            "adversarial_model": selected_model,
            "effective_model": verified_model,
            "specialists_completed": 0,
            "consolidator_completed": True,
            "verdict": verdict,
        }
    )
    if accepted_attempt:
        base["effective_provider"] = accepted_attempt.get("observed_provider")
        base["effective_model"] = accepted_attempt.get("observed_model") or verified_model
        base["usage"] = accepted_attempt.get("usage")
        base["cost"] = accepted_attempt.get("cost")
    scope_error = bind_scope(base, args)
    if scope_error:
        base["runner_mode"] = "incomplete"
        base["verdict"] = "INCOMPLETE"
        base["consolidator_completed"] = False
        persist_report(Path(args.review_output_path), _incomplete_report_body(scope_error), base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2
    try:
        if scope != base["_scope"]:
            raise ValueError("captured scope changed during review")
        validate_review_decisions(selected_decisions, base["_scope"], [], verdict, require_reviewed_files=True)
    except (ValueError, KeyError, TypeError) as exc:
        base["runner_mode"] = "incomplete"
        base["verdict"] = "INCOMPLETE"
        base["consolidator_completed"] = False
        base["fallback_reason"] = f"review decisions no longer match the validated scope: {exc}"
        persist_report(Path(args.review_output_path), _incomplete_report_body(base["fallback_reason"]), base, args.branch)
        print(json.dumps({**base, "report_path": args.review_output_path}))
        return 2
    if accepted_attempt is not None:
        accepted_attempt["fallback_reason"] = base["fallback_reason"]
    base["_retain_exact_body"] = True
    base["_decisions"] = selected_decisions
    persist_report(Path(args.review_output_path), output, base, args.branch)
    print(json.dumps({**base, "report_path": args.review_output_path, "exit_status": 0}))
    return 0


def _record_angle_count(args, metadata, completed, errors):
    metadata["specialists_completed"] = completed
    if args.runner_mode == "incomplete":
        if args.specialists_completed != completed:
            errors.append(f"handoff claimed specialists_completed={args.specialists_completed}, "
                          f"verified specialist count: {completed}")
        if metadata["fallback_reason"]:
            errors.insert(0, metadata["fallback_reason"])
    if errors:
        metadata["fallback_reason"] = "; ".join(errors)


def _attach_carry_plan(data, plan_bytes):
    """Parent-supplied file-local credit: the host, not the reviewer, attaches it."""
    plan = _load_review_packet(plan_bytes.decode("utf-8"))
    if isinstance(plan, dict) and "carry_units" in plan:
        plan = plan["carry_units"]
    if isinstance(plan, list):
        plan = {name: plan for name in "abcdef"}
    if not isinstance(plan, dict) or any(name not in "abcdef" or not isinstance(units, list) or not all(isinstance(u, dict) and isinstance(u.get("path"), str) for u in units) for name, units in plan.items()):
        raise ValueError("carry plan must contain per-angle unit lists")
    packets = _load_review_packet(data.decode("utf-8"))
    if not isinstance(packets, dict):
        raise ValueError("expected an object keyed by specialist a through f")
    for name, packet in packets.items():
        if not isinstance(packet, dict) or not packet:
            continue
        units = plan.get(name, [])
        if not units:
            continue
        files = packet.get("reviewed_files")
        fresh = {f for f in files if isinstance(f, str)} if isinstance(files, list) else set()
        packets[name] = {**packet, "carried_units": [u for u in units if u.get("path") not in fresh]}
    return json.dumps(packets, sort_keys=True).encode("utf-8")


def _writer_angles(args, metadata, scope_error, *, finding_cache=None):
    is_six = args.runner_mode in {"canonical-six-angle", "dispatched-six-angle"}
    check_packets = is_six or (args.runner_mode == "incomplete" and args.angle_results is not None)
    try:
        if args.angle_results:
            metadata["_angle_bytes"] = read_review_file(args.angle_results, 32 * 1024 * 1024)
            if getattr(args, "carry_plan", None):
                metadata["_angle_bytes"] = _attach_carry_plan(metadata["_angle_bytes"], read_review_file(args.carry_plan, 32 * 1024 * 1024))
        if scope_error or not check_packets:
            return [], is_six
        if not args.angle_results:
            raise ValueError("six-angle results are required")
        findings, completed, errors = inspect_angle_packets(metadata["_angle_bytes"], metadata["_scope"], finding_cache=finding_cache)
    except (OSError, ValueError) as exc:
        count = "unknown" if check_packets else args.specialists_completed
        _record_angle_count(args, metadata, count, [f"angle evidence unavailable: {exc}"])
        return [], True
    _record_angle_count(args, metadata, completed, errors)
    claimed_complete = args.specialists_completed == 6 and args.consolidator_completed
    return findings, bool(errors) or not claimed_complete


def _writer_decisions(args, metadata, scope_error, findings, body, *, finding_cache=None):
    passing = args.verdict.upper() in {"PASS", "PASS-WITH-TRIAGE"}
    failing = args.verdict.upper() == "FAIL"
    invalid_pass = passing and not valid_passing_report(body, args.verdict)
    invalid_fail = failing and not valid_review_report(body, "FAIL")
    if invalid_pass or invalid_fail:
        metadata["fallback_reason"] = "report body is incomplete or contradicts the declared verdict"
    if not (passing or failing):
        return invalid_pass, invalid_fail
    try:
        if not args.review_decisions or scope_error:
            raise ValueError("completed review requires candidate-bound decisions")
        decisions = _load_review_packet(read_review_file(args.review_decisions, 32 * 1024 * 1024).decode("utf-8"))
        # Keep the parseable attempt beside an incomplete report as evidence of
        # the exact declared paths that failed coverage validation.
        metadata["_decisions"] = decisions
        is_six = args.runner_mode in {"canonical-six-angle", "dispatched-six-angle"}
        if is_six and metadata.get("_angle_bytes"):
            packets = json.loads(metadata["_angle_bytes"].decode("utf-8"))
            if any(packet.get("review_contract_version") != decisions.get("review_contract_version") for packet in packets.values() if isinstance(packet, dict)):
                raise ValueError("angle and decision review contract versions differ")
        validate_review_decisions(
            decisions,
            metadata["_scope"],
            findings,
            args.verdict,
            require_reviewed_files=not is_six,
            finding_cache=finding_cache,
        )
        metadata["review_contract_version"] = decisions["review_contract_version"]
        _require_finding_decision(body, decisions)
        if is_six and metadata.get("_angle_bytes"):
            check_discoveries(decisions, json.loads(metadata["_angle_bytes"].decode("utf-8")), metadata["_scope"])
    except (OSError, ValueError, KeyError, TypeError) as exc:
        metadata["fallback_reason"] = f"invalid review decisions: {exc}"
        if passing:
            invalid_pass = True
        else:
            invalid_fail = True
    return invalid_pass, invalid_fail


def _writer_material(args, metadata):
    """Retain both material-decision packets byte for byte so the header can bind them."""
    impacts, dispositions = getattr(args, "material_impacts", None), getattr(args, "material_dispositions", None)
    if not impacts and not dispositions:
        return False
    try:
        if not impacts or not dispositions:
            raise ValueError("both material impact packets are required")
        metadata["_material_impacts"] = read_review_file(impacts, 32 * 1024 * 1024)
        metadata["_material_dispositions"] = read_review_file(dispositions, 32 * 1024 * 1024)
    except (OSError, ValueError) as exc:
        metadata["fallback_reason"] = f"material decision evidence unavailable: {exc}"
        return True
    return False


def _writer_metadata(args):
    return {
        "generated": datetime.now(timezone.utc).isoformat(),
        "review_contract_version": 2,
        "runner_mode": args.runner_mode,
        "specialists_completed": args.specialists_completed,
        "consolidator_completed": args.consolidator_completed,
        "adversarial_model": args.adversarial_model or None,
        "fallback_reason": args.fallback_reason or None,
        "base_commit": args.base_commit,
        "diff_path": args.diff_path,
        "verdict": args.verdict,
        "requested_model": args.requested_model,
        # Keep legacy CLI compatibility, but never promote this unbound scalar.
        "effective_model": None,
    }


def _bind_cli_publication(args, metadata, body):
    if not args.attempts_file or not re.fullmatch(r"[0-9a-f]{64}", args.expected_attempts_sha256 or ""):
        raise ValueError("missing or invalid producer execution reference")
    data = read_review_file(args.attempts_file, 32 * 1024 * 1024)
    if hashlib.sha256(data).hexdigest() != args.expected_attempts_sha256:
        raise ValueError("attempt file differs from the selected producer execution")
    value = json.loads(data.decode("utf-8"))
    if not isinstance(value, list) or any(not isinstance(item, dict) for item in value):
        raise ValueError("attempt receipts must be a JSON array of objects")
    accepted = [item for item in value if item.get("outcome") == "accepted"]
    if len(accepted) != 1:
        raise ValueError("attempt receipts must identify exactly one accepted invocation")
    winner = accepted[0]
    required = ("attempt_ref", "worker_id", "observed_provider", "observed_model", "evidence_ref")
    if any(not isinstance(winner.get(key), str) or not winner[key].strip() for key in required):
        raise ValueError("accepted attempt lacks worker-correlated identity evidence")
    if winner.get("cli") != args.adversarial_model:
        raise ValueError("selected CLI differs from the accepted invocation")
    if winner.get("packet_sha256") != _packet_sha256(body, metadata["_decisions"]):
        raise ValueError("report or decisions differ from the accepted packet")
    if "requested_model" not in winner or not isinstance(winner["requested_model"], (str, type(None))):
        raise ValueError("missing or invalid original model request")
    if args.requested_model is not None and args.requested_model != winner["requested_model"]:
        raise ValueError("requested model differs from the producer request")
    reason = winner.get("fallback_reason")
    if not _meaningful(reason):
        raise ValueError("accepted receipt lacks the producer's fallback reason")
    if args.fallback_reason is not None and args.fallback_reason != reason:
        raise ValueError("fallback reason differs from the producer decision")
    metadata.update(_attempt_bytes=data, attempts=value, effective_provider=winner["observed_provider"],
                    effective_model=winner["observed_model"], cost=winner.get("cost"),
                    usage=winner.get("usage"), requested_model=winner["requested_model"], fallback_reason=reason)


def _meaningful(value):
    return isinstance(value, str) and value.strip().strip("`").strip().lower() not in {"", "none", "unknown"}


def _writer_runner_state(args, metadata, scope_error, incomplete_six):
    incomplete_cli = args.runner_mode == "adversarial-cli" and (
        args.specialists_completed != 0 or not args.consolidator_completed
        or not _meaningful(args.adversarial_model) or not _meaningful(metadata.get("fallback_reason")))
    incomplete_dispatched = args.runner_mode == "dispatched-six-angle" and not _meaningful(args.fallback_reason)
    diagnostic = args.runner_mode in {"manual-diagnostic", "incomplete"}
    invalid_verdict = args.verdict.upper() not in {"PASS", "PASS-WITH-TRIAGE", "FAIL"}
    incomplete = any((scope_error, incomplete_six, incomplete_cli, incomplete_dispatched, diagnostic, invalid_verdict))
    if incomplete:
        if not diagnostic:
            metadata["runner_mode"] = "incomplete"
        metadata["verdict"] = "INCOMPLETE"
        metadata["fallback_reason"] = metadata.get("fallback_reason") or "review evidence is incomplete or diagnostic"
    return bool(incomplete)


def _finish_written_report(args, metadata, body, invalid):
    if invalid:
        metadata["runner_mode"] = "incomplete"
        metadata["verdict"] = "INCOMPLETE"

    if metadata["verdict"] == "INCOMPLETE":
        metadata["consolidator_completed"] = False
        reason = metadata.get("fallback_reason") or "report body or review decisions are incomplete or contradictory"
        metadata["fallback_reason"] = reason
        body = _incomplete_report_body(str(reason))
    persist_report(Path(args.review_output_path), body, metadata, args.branch)
    print(json.dumps({**metadata, "report_path": args.review_output_path}))


def write_report(args: argparse.Namespace) -> int:
    """Persist Workflow/dispatch output using the same metadata contract as CLI fallback."""
    metadata = _writer_metadata(args)
    scope_error = bind_scope(metadata, args)
    finding_cache = {}
    angle_findings, incomplete_six = _writer_angles(args, metadata, scope_error, finding_cache=finding_cache)
    incomplete_six = _writer_material(args, metadata) or incomplete_six
    try:
        body = read_review_file(args.body_file, 32 * 1024 * 1024).decode("utf-8")
    except (OSError, ValueError, UnicodeError) as exc:
        metadata["runner_mode"] = "incomplete"
        metadata["verdict"] = "INCOMPLETE"
        metadata["fallback_reason"] = f"review body unavailable: {exc}"
        _finish_written_report(args, metadata, "", False)
        return 2
    invalid = any(_writer_decisions(args, metadata, scope_error, angle_findings, body, finding_cache=finding_cache))
    if scope_error:
        metadata["fallback_reason"] = scope_error
    if args.runner_mode == "adversarial-cli" and not scope_error and not invalid and "_decisions" in metadata:
        try:
            if args.specialists_completed != 0 or not args.consolidator_completed or not _meaningful(args.adversarial_model):
                raise ValueError("invalid CLI runner metadata")
            _bind_cli_publication(args, metadata, body)
        except (OSError, ValueError) as exc:
            metadata.pop("_decisions", None)
            metadata.update(verdict="INCOMPLETE", runner_mode="incomplete", requested_model=None,
                            fallback_reason=f"CLI publication failed: {exc}")
            _finish_written_report(args, metadata, "**INCOMPLETE** — " + metadata["fallback_reason"], False)
            return 2
    incomplete = _writer_runner_state(args, metadata, scope_error, incomplete_six)
    _finish_written_report(args, metadata, body, incomplete or invalid)
    return 2 if incomplete or invalid else 0


def specialist_count(value: str) -> int | str:
    if value == "unknown":
        return value
    try:
        count = int(value)
    except ValueError as exc:
        raise argparse.ArgumentTypeError("expected 0–6 or unknown") from exc
    if count < 0 or count > 6:
        raise argparse.ArgumentTypeError("expected 0–6 or unknown")
    return count


def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description=__doc__)
    sub = p.add_subparsers(dest="command", required=True)
    validate = sub.add_parser("validate-scope")
    validate.add_argument("--scope-file", required=True)
    validate.add_argument("--project-root", required=True)
    validate.add_argument("--source-root", required=True)
    validate.add_argument("--shark-project-root")
    validate.add_argument("--preview-file")
    select = sub.add_parser("select")
    select.add_argument("--workflow-available", action=argparse.BooleanOptionalAction, default=None)
    select.add_argument("--agent-dispatch-available", action=argparse.BooleanOptionalAction, default=None)
    select.add_argument("--host", choices=["codex", "claude", "unknown"], default=None)
    select.add_argument("--codex-command")
    select.add_argument("--claude-command")
    run = sub.add_parser("run-cli")
    run.add_argument("--prompt-file", required=True)
    run.add_argument("--project-root", required=True)
    run.add_argument("--source-root", required=True)
    run.add_argument("--shark-project-root")
    run.add_argument("--diff-path", required=True)
    run.add_argument("--base-commit", required=True)
    run.add_argument("--review-output-path", required=True)
    run.add_argument("--branch", default="unknown")
    run.add_argument("--scope-file")
    run.add_argument("--requested-model")
    run.add_argument("--effective-model", help="host-verified model for the preferred CLI attempt")
    run.add_argument("--fallback-effective-model", help="host-verified model for the comparable fallback attempt")
    run.add_argument("--require-verified-identity", action="store_true")
    run.add_argument("--host", choices=["codex", "claude", "unknown"], default=None)
    run.add_argument("--timeout", type=float, default=600)
    run.add_argument("--workflow-available", action=argparse.BooleanOptionalAction, default=None)
    run.add_argument("--agent-dispatch-available", action=argparse.BooleanOptionalAction, default=None)
    run.add_argument("--codex-command")
    run.add_argument("--claude-command")
    write = sub.add_parser("write-report")
    write.add_argument("--body-file", required=True)
    write.add_argument("--project-root", required=True)
    write.add_argument("--source-root", required=True)
    write.add_argument("--shark-project-root")
    write.add_argument("--review-output-path", required=True)
    write.add_argument("--runner-mode", required=True, choices=["canonical-six-angle", "dispatched-six-angle", "adversarial-cli", "manual-diagnostic", "incomplete"])
    write.add_argument("--specialists-completed", required=True, type=specialist_count)
    write.add_argument("--consolidator-completed", required=True, type=lambda value: value.lower() == "true")
    write.add_argument("--adversarial-model")
    write.add_argument("--fallback-reason")
    write.add_argument("--base-commit", required=True)
    write.add_argument("--diff-path", required=True)
    write.add_argument("--verdict", required=True)
    write.add_argument("--branch", default="unknown")
    write.add_argument("--scope-file")
    write.add_argument("--angle-results")
    write.add_argument("--material-impacts", help="expected material impact packet to retain and bind in the report header")
    write.add_argument("--material-dispositions", help="material disposition packet to retain and bind in the report header")
    write.add_argument("--carry-plan", help="parent-verified JSON list of file-local credited units")
    write.add_argument("--review-decisions")
    write.add_argument("--requested-model")
    write.add_argument("--effective-model")
    write.add_argument("--attempts-file")
    write.add_argument("--expected-attempts-sha256")
    return p


def main() -> int:
    args = parser().parse_args()
    if args.command == "validate-scope":
        try:
            scope_bytes = read_review_file(args.scope_file, 32 * 1024 * 1024)
            scope = json.loads(scope_bytes.decode("utf-8"))
            parent_capture = _parent_capture_matches(scope_bytes, scope)
            validate_scope(scope, scope["base_commit"], scope["diff_path"], args.project_root, args.source_root, args.shark_project_root, parent_capture=parent_capture)
            result = {"valid": True, "candidate_tree": scope["candidate_tree"], "diff_sha256": scope["diff_sha256"]}
            if parent_capture:
                receipt = json.loads(read_review_file(os.environ["REVIEW_PARENT_CAPTURE_RECEIPT"], 2 * 1024 * 1024))
                if not isinstance(receipt, dict) or not isinstance(receipt.get("run_id"), str) or not receipt["run_id"]:
                    raise ValueError("parent capture receipt must be a JSON object with run_id")
                result["capture_binding"] = {"run_id": receipt["run_id"], "scope_digest": hashlib.sha256(scope_bytes).hexdigest()}
        except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
            print(json.dumps({"valid": False, "error": str(exc)}))
            return 2
        if parent_capture and args.preview_file:
            try:
                from review_assignments import verify_assignments
                preview = json.loads(read_review_file(args.preview_file, 32 * 1024 * 1024))
                run_dir = Path(os.environ["REVIEW_PARENT_CAPTURE_RECEIPT"]).parent.resolve(strict=True)
                result["review_assignments"] = verify_assignments(scope, preview, receipt, run_dir)
                result["review_preview"] = preview
            except (OSError, ValueError, KeyError, TypeError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
                result["preview_error"] = str(exc)
        print(json.dumps(result))
        return 0
    if args.command == "select":
        caps = detect_capabilities(args.workflow_available, args.agent_dispatch_available, args.codex_command, args.claude_command)
        print(json.dumps({"capabilities": asdict(caps), **select_runner(caps, args.host)}))
        return 0
    if args.command == "write-report":
        return write_report(args)
    return run_cli(args)


if __name__ == "__main__":
    sys.exit(main())
