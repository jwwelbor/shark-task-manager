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


def split_stageable(root, paths, env):
    """Split paths by whether `git add` can stage them over the index named in env.

    `git add` rejects a name that is in neither that index nor the worktree,
    which is the state of a removal that HEAD already contains.
    """
    listed = _git(root, '--literal-pathspecs', 'ls-files', '-z', '--cached', '--others', '--', *paths, env=env)
    # '.' is the whole tree, present as soon as anything is listed.
    present = {'.'} if listed else set()
    for entry in listed.split(b'\0'):
        name = os.fsdecode(entry).rstrip('/')
        while name and name not in present:
            present.add(name)
            name = name.rpartition('/')[0]
    stageable, missing = [], []
    for path in paths:
        (stageable if os.path.normpath(path).replace(os.sep, '/') in present else missing).append(path)
    return stageable, missing


def changed_paths(root, start, end):
    names = _git(root, 'diff', '--name-only', '-z', start, end)
    return [git_path_text(raw) for raw in names.split(b'\0') if raw]


def successor_delta(root, base, predecessor, candidate, allow_siblings=False):
    """A comparison supplies inputs to review. It cannot authenticate an inspection."""
    if not isinstance(predecessor, str) or not re.fullmatch(r'(?:[0-9a-f]{40}|[0-9a-f]{64})', predecessor):
        return None
    try:
        if _git(root, 'cat-file', '-t', predecessor).strip() != b'commit':
            return None
        _git(root, 'merge-base', '--is-ancestor', base, predecessor)
        if not allow_siblings:
            _git(root, 'merge-base', '--is-ancestor', predecessor, candidate)
        tree = _git(root, 'rev-parse', predecessor + '^{tree}').decode('ascii').strip()
        patch = _git(root, 'diff', '--no-ext-diff', '--binary', predecessor, candidate)
        return {
            'predecessor_commit': predecessor,
            'predecessor_tree': tree,
            'changed_files': changed_paths(root, predecessor, candidate),
            'diff_sha256': hashlib.sha256(patch).hexdigest(),
        }
    except (OSError, subprocess.CalledProcessError, subprocess.TimeoutExpired, OutputLimitExceeded):
        # The complete baseline comparison remains available for a fresh review.
        return None
