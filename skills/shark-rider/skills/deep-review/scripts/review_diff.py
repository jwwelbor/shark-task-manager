"""Compare frozen Git objects in the repository used for review capture."""
import hashlib
import os
import re
import subprocess

from bounded_git import OutputLimitExceeded, run as run_bounded_git
from review_status import git_path_text


def _git(root, *args, env=None):
    return run_bounded_git(['git', '-c', 'core.fsmonitor=false', '-C', str(root), *args],
                           env=env, check=True, capture_output=True).stdout


def staging_commands(root, paths, env):
    """Plan the `git add` calls that stage paths over the index named in env.

    `add -u` stages changes to tracked files, even under an ignored directory,
    where `add -A` exits non-zero. `add -A` is therefore limited to names that
    hold untracked files that are not ignored. Neither reaches a new ignored file
    that the source index holds, so those are added by file name. Also return the
    paths no call can name, such as a removal that HEAD already contains.
    """
    commands, named = [], set()
    staged = _staged_additions(root, paths, env)
    for flag, listing in (('-u', ['--cached']), ('-A', ['--others', '--exclude-standard'])):
        present = _present_names(_listed(root, paths, env, *listing))
        matched = [path for path in paths if _git_name(path) in present]
        # `git add` without a pathspec would stage the whole worktree.
        if matched:
            commands.append(['--literal-pathspecs', 'add', flag, '--', *matched])
            named.update(matched)
    if staged:
        # `-f` is given file names only, so it takes no unstaged ignored file along.
        commands.append(['--literal-pathspecs', 'add', '-f', '--', *map(os.fsdecode, staged)])
        present = _present_names(staged)
        named.update(path for path in paths if _git_name(path) in present)
    return commands, [path for path in paths if path not in named]


def _staged_additions(root, paths, env):
    """Selected files the source index holds, the index in env lacks, and the worktree has."""
    skip = {*_listed(root, paths, env, '--cached'), *_listed(root, paths, None, '--deleted')}
    return sorted(set(_listed(root, paths, None, '--cached')) - skip)


def _listed(root, paths, env, *listing):
    listed = _git(root, '--literal-pathspecs', 'ls-files', '-z', *listing, '--', *paths, env=env)
    return [name for name in listed.split(b'\0') if name]


def _git_name(path):
    return os.path.normpath(path).replace(os.sep, '/')


def _present_names(listed):
    """Index Git names and their parent directories."""
    # '.' is the whole tree, present as soon as anything is listed.
    present = {'.'} if listed else set()
    for entry in listed:
        name = os.fsdecode(entry).rstrip('/')
        while name and name not in present:
            present.add(name)
            name = name.rpartition('/')[0]
    return present


def changed_paths(root, start, end, *, no_renames=False):
    flags = ['--no-ext-diff', '--no-renames'] if no_renames else []
    names = _git(root, 'diff', *flags, '--name-only', '-z', start, end)
    return [git_path_text(raw) for raw in names.split(b'\0') if raw]


def rename_sources(root, start, end):
    """Map detected rename destinations to original paths across frozen Git objects."""
    raw = _git(root, 'diff', '--no-ext-diff', '--name-status', '-z', '--find-renames', start, end)
    if raw and not raw.endswith(b'\0'):
        raise ValueError('invalid frozen rename status')
    parts = raw.split(b'\0')[:-1] if raw else []
    result = {}
    i = 0
    while i < len(parts):
        status = parts[i].decode('ascii', errors='strict')
        i += 1
        if i >= len(parts):
            raise ValueError('invalid frozen rename status')
        first = git_path_text(parts[i])
        i += 1
        if status.startswith(('R', 'C')):
            if i >= len(parts):
                raise ValueError('invalid frozen rename status')
            destination = git_path_text(parts[i])
            i += 1
            if status.startswith('R'):
                result[destination] = first
    return result


def _verify_predecessor_ancestry(root, predecessor, candidate):
    """Accept direct ancestors or isolated review snapshots branched off an ancestor."""
    try:
        _git(root, 'merge-base', '--is-ancestor', predecessor, candidate)
        return
    except subprocess.CalledProcessError:
        subject = _git(root, 'log', '-1', '--format=%s', predecessor).decode('utf-8', 'replace').strip()
        parents = _git(root, 'rev-list', '--parents', '-n', '1', predecessor).decode('ascii').split()
        if subject == 'Shark isolated review snapshot v1' and len(parents) == 2:
            _git(root, 'merge-base', '--is-ancestor', parents[1], candidate)
            return
        raise


def _single_successor_delta(root, base, predecessor, candidate, allow_siblings=False):
    if not isinstance(predecessor, str) or not re.fullmatch(r'(?:[0-9a-f]{40}|[0-9a-f]{64})', predecessor):
        return None
    try:
        if _git(root, 'cat-file', '-t', predecessor).strip() != b'commit':
            return None
        _git(root, 'merge-base', '--is-ancestor', base, predecessor)
        if not allow_siblings:
            _verify_predecessor_ancestry(root, predecessor, candidate)
        tree = _git(root, 'rev-parse', predecessor + '^{tree}').decode('ascii').strip()
        patch = _git(root, 'diff', '--no-ext-diff', '--binary', predecessor, candidate)
        return {
            'predecessor_commit': predecessor,
            'predecessor_tree': tree,
            'changed_files': changed_paths(root, predecessor, candidate, no_renames=True),
            'diff_sha256': hashlib.sha256(patch).hexdigest(),
        }
    except (OSError, subprocess.CalledProcessError, subprocess.TimeoutExpired, OutputLimitExceeded):
        # The complete baseline comparison remains available for a fresh review.
        return None


def successor_delta(root, base, predecessor, candidate, allow_siblings=False, additional_commits=None):
    """A comparison supplies inputs to review. It cannot authenticate an inspection."""
    primary = _single_successor_delta(root, base, predecessor, candidate, allow_siblings=allow_siblings)
    if primary is None or not additional_commits:
        return primary
    extras = []
    for commit in additional_commits:
        extra = _single_successor_delta(root, base, commit, candidate, allow_siblings=allow_siblings)
        if extra is None:
            return None
        extras.append(extra)
    primary['additional_predecessors'] = extras
    return primary
