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
    hold untracked files that are not ignored. Also return the paths neither call
    can name, such as a removal that HEAD already contains.
    """
    commands, named = [], set()
    for flag, listing in (('-u', ['--cached']), ('-A', ['--others', '--exclude-standard'])):
        listed = _git(root, '--literal-pathspecs', 'ls-files', '-z', *listing, '--', *paths, env=env)
        present = _present_names(listed)
        matched = [path for path in paths if os.path.normpath(path).replace(os.sep, '/') in present]
        # `git add` without a pathspec would stage the whole worktree.
        if matched:
            commands.append(['--literal-pathspecs', 'add', flag, '--', *matched])
            named.update(matched)
    return commands, [path for path in paths if path not in named]


def _present_names(listed):
    """Index NUL-separated Git names and their parent directories."""
    # '.' is the whole tree, present as soon as anything is listed.
    present = {'.'} if listed else set()
    for entry in listed.split(b'\0'):
        name = os.fsdecode(entry).rstrip('/')
        while name and name not in present:
            present.add(name)
            name = name.rpartition('/')[0]
    return present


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
