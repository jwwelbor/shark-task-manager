"""Validate parent-prepared, scope-bound reviewer assignments before launch."""
import hashlib
from pathlib import Path
import subprocess

from bounded_git import run as run_bounded_git
from review_diff import rename_sources
from safe_review_io import read_review_file


def _patch(root, start, candidate, paths):
    if not paths:
        return b''
    command = ['git', '-c', 'core.fsmonitor=false', '--literal-pathspecs', '-C', root,
               'diff', '--no-ext-diff', '--no-renames', '--binary', start, candidate, '--', *paths]
    return run_bounded_git(command, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout


def _verify_patch(path, digest, expected, run_dir):
    target = Path(path)
    if target.parent.resolve(strict=True) != run_dir:
        raise ValueError('assignment patch is outside parent run')
    data = read_review_file(target, 128 * 1024 * 1024)
    if hashlib.sha256(data).hexdigest() != digest or data != expected:
        raise ValueError('assignment patch differs from frozen Git objects')


def _rename_context(paths, renames):
    selected, result = set(paths), []
    for path in paths:
        source = renames.get(path)
        if source and source not in selected:
            result.append(source)
            selected.add(source)
    return result


def verify_assignments(scope, preview, receipt, run_dir):
    assignment = preview['review_assignments']
    if (preview.get('run_id') != receipt['run_id'] or preview.get('scope_digest') != receipt['scope_digest'] or
        preview.get('candidate_commit') != scope['candidate_commit'] or preview.get('candidate_tree') != scope['candidate_tree'] or
        assignment.get('run_id') != receipt['run_id'] or assignment.get('scope_digest') != receipt['scope_digest']):
        raise ValueError('preview assignment binding differs')
    manifest = scope['changed_files']
    manifest_set = set(manifest)
    delta = scope.get('successor_delta') or {}
    changed = delta.get('changed_files', [])
    root, candidate = scope['project_root'], scope['candidate_commit']
    predecessor = delta.get('predecessor_commit', candidate)
    base_renames = rename_sources(root, scope['base_commit'], candidate)
    delta_renames = rename_sources(root, predecessor, candidate)
    delta_context = _rename_context(changed, delta_renames)
    effective = [*changed, *delta_context]
    extra_targets = []
    for extra_delta in delta.get('additional_predecessors') or []:
        extra_start = extra_delta.get('predecessor_commit', candidate)
        extra_changed = extra_delta.get('changed_files', [])
        extra_renames = rename_sources(root, extra_start, candidate)
        extra_context = _rename_context(extra_changed, extra_renames)
        effective.extend(extra_changed)
        effective.extend(extra_context)
        extra_targets.append((extra_start, extra_delta.get('predecessor_tree', ''), extra_changed, extra_context))
    successor_only = list(dict.fromkeys(p for p in effective if p not in manifest_set))
    if ('successor_only_paths' in preview and preview.get('successor_only_paths') != successor_only) or (
        'successor_only_count' in preview and preview.get('successor_only_count') != len(successor_only)
    ):
        raise ValueError('preview successor-only paths differ')
    units, carries = preview['units'], preview['carry_units']
    angles = assignment['angles']
    if set(angles) != set('abcdef'):
        raise ValueError('assignment angles differ')
    extra_patches = [_patch(root, start, candidate, [*paths, *ctx]) for start, _, paths, ctx in extra_targets]
    for angle in 'abcdef':
        rows = [row for row in units if row['angle'] == angle]
        if [row['path'] for row in rows] != manifest or any(row['disposition'] not in ('fresh', 'carried') for row in rows):
            raise ValueError('assignment units differ from manifest')
        fresh = [row['path'] for row in rows if row['disposition'] == 'fresh']
        carried = [row['path'] for row in rows if row['disposition'] == 'carried']
        if [unit['path'] for unit in carries.get(angle, [])] != carried:
            raise ValueError('assignment carried paths differ')
        item = angles[angle]
        if item['fresh_paths'] != fresh or item['delta_paths'] != changed:
            raise ValueError('assignment paths differ')
        if item.get('successor_only_paths') != successor_only:
            raise ValueError('assignment successor-only paths differ')
        base_context = _rename_context(fresh, base_renames)
        if item['base_context_paths'] != base_context or item['delta_context_paths'] != delta_context:
            raise ValueError('assignment rename context differs')
        base = _patch(root, scope['base_commit'], candidate, fresh + base_context)
        successor = _patch(root, predecessor, candidate, changed + delta_context)
        _verify_patch(item['base_diff_path'], item['base_diff_sha256'], base, run_dir)
        _verify_patch(item['delta_diff_path'], item['delta_diff_sha256'], successor, run_dir)
        _verify_additional_diffs(item.get('additional_delta_diffs'), extra_targets, extra_patches, run_dir)
    return assignment


def _verify_additional_diffs(got, targets, patches, run_dir):
    if not targets:
        if got:
            raise ValueError('unexpected additional comparison assignments')
        return
    if not isinstance(got, list) or len(got) != len(targets):
        raise ValueError('additional comparison assignments differ')
    for entry, (start, tree, paths, ctx), patch in zip(got, targets, patches):
        if (not isinstance(entry, dict) or entry.get('predecessor_commit') != start or
                (entry.get('predecessor_tree', '') and tree and entry.get('predecessor_tree') != tree) or
                entry.get('delta_paths') != paths or entry.get('delta_context_paths') != ctx):
            raise ValueError('additional comparison paths differ')
        _verify_patch(entry['delta_diff_path'], entry['delta_diff_sha256'], patch, run_dir)
