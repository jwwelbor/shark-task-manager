#!/usr/bin/env python3
"""Create an isolated, committed review snapshot from explicitly selected paths.

The source index and worktree are never changed. The caller must enumerate all
candidate paths, including relevant untracked files, and inspect the resulting
base-to-candidate manifest before dispatching review.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
from bounded_git import run as run_bounded_git
import tempfile

from review_diff import staging_commands
from source_inventory import source_inventory
from review_status import git_path_text, registered_worktrees, runtime_prefix, runtime_project, selection_overlaps_runtime


def _validate_metadata_path(path, root, destination, parser):
    if path.exists() or path.resolve().is_relative_to(root) or path.resolve().is_relative_to(destination.resolve()):
        parser.error('metadata-file must be new and outside both worktrees')


def _validate_paths(args, parser):
    root = Path(args.project_root).resolve(strict=True)
    destination = Path(args.destination).absolute()
    metadata_path = Path(args.metadata_file).absolute()
    if not metadata_path.parent.is_dir():
        parser.error('metadata-file parent must already exist')
    _validate_metadata_path(metadata_path, root, destination, parser)
    if destination.exists():
        parser.error('destination already exists')
    if destination.resolve().is_relative_to(root):
        parser.error('destination must be outside the source worktree')
    for path in args.paths:
        candidate = Path(path)
        if candidate.is_absolute() or '..' in candidate.parts or path in ('', '.'):
            parser.error(f'path must name a repository-relative candidate: {path!r}')
    return root, destination, metadata_path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project-root', required=True)
    parser.add_argument('--shark-project-root', help='Shark project root within the repository; defaults to the repository root')
    parser.add_argument('--destination', required=True)
    parser.add_argument('--metadata-file', required=True)
    parser.add_argument('paths', nargs='+', help='explicit repository-relative candidate paths')
    args = parser.parse_args()
    root, destination, metadata_path = _validate_paths(args, parser)
    def git(*argv, env=None, input=None):
        return run_bounded_git(['git', '-c', 'core.fsmonitor=false', '-C', str(root), *argv], env=env, input=input,
                              text=True, check=True, capture_output=True).stdout.strip()
    if Path(git('rev-parse', '--show-toplevel')).resolve() != root:
        parser.error('project-root must be the repository root')
    project = runtime_project(root, args.shark_project_root or root)
    prefix = runtime_prefix(project)
    worktrees = registered_worktrees(root, project)
    if any(selection_overlaps_runtime(os.fsencode(path), reserved) for path in args.paths for reserved in [prefix, *worktrees]):
        parser.error('runtime artifacts cannot be selected as source')
    head = git('rev-parse', 'HEAD')
    # A single snapshot tree cannot represent two different versions of one
    # selected file. Never silently discard either the staged or worktree one.
    def names(*argv, paths):
        raw = run_bounded_git(['git', '-c', 'core.fsmonitor=false', '-C', str(root), '--literal-pathspecs', *argv, '-z', '--', *paths], check=True, capture_output=True).stdout
        return {os.fsdecode(path) for path in raw.split(b'\0') if path}
    def changed_names(*options):
        return names('diff', *options, '--name-only', '--no-renames', paths=args.paths)
    staged = changed_names('--cached')
    divergent = staged & changed_names()
    # `diff` never lists untracked files, so a staged removal whose file is still
    # on disk needs its own check.
    removed = sorted(changed_names('--cached', '--diff-filter=D'))
    if removed:
        divergent |= set(removed) & names('ls-files', '--others', paths=removed)
    if divergent:
        parser.error('selected paths have divergent staged and worktree versions: ' + ', '.join(sorted(divergent)))
    inventory = source_inventory(root, project)
    staged_diff = run_bounded_git(['git', '-c', 'core.fsmonitor=false', '-C', str(root), '--literal-pathspecs', 'diff', '--no-ext-diff', '--cached', '--binary', head, '--', *args.paths], check=True, capture_output=True).stdout
    with tempfile.TemporaryDirectory(prefix='review-index-') as temp:
        env = dict(os.environ, GIT_INDEX_FILE=str(Path(temp) / 'index'),
                   GIT_AUTHOR_NAME='Review Snapshot', GIT_AUTHOR_EMAIL='review-snapshot@localhost',
                   GIT_COMMITTER_NAME='Review Snapshot', GIT_COMMITTER_EMAIL='review-snapshot@localhost')
        git('read-tree', head, env=env)
        commands, missing = staging_commands(root, args.paths, env)
        unknown = [path for path in missing if not git('--literal-pathspecs', 'log', '-1', '--format=%H', head, '--', path)]
        if unknown:
            parser.error('selected paths exist neither in the worktree nor in HEAD history (ignored files are not staged): ' + ', '.join(sorted(unknown)))
        for command in commands:
            git(*command, env=env)
        tree = git('write-tree', env=env)
        commit = git('-c', 'commit.gpgsign=false', 'commit-tree', tree, '-p', head,
                     env=env, input='Shark isolated review snapshot v1\n')
    git('worktree', 'add', '--detach', str(destination), commit)
    # Git path bytes use UTF-8 with surrogateescape in the JSON protocol, regardless of the argv locale.
    selected_paths = [os.fsencode(path).decode("utf-8", "surrogateescape") for path in args.paths]
    metadata = {'project_root': str(destination), 'source_root': str(root), 'runtime_project': project,
                'source_commit': head, 'candidate_commit': commit, 'candidate_tree': tree,
                'selected_paths': [git_path_text(os.fsencode(path)) for path in args.paths],
                'selected_index_sha256': hashlib.sha256(staged_diff).hexdigest(),
                'source_inventory_sha256': inventory}
    # A worktree-local marker survives an ordinary amend/reword of the
    # synthetic commit; its subject alone is not durable provenance.
    git_dir = Path(run_bounded_git(['git', '-c', 'core.fsmonitor=false', '-C', str(destination), 'rev-parse', '--absolute-git-dir'],
                                  check=True, capture_output=True, text=True).stdout.strip())
    with (git_dir / 'shark-review-source.json').open('x', encoding='utf-8') as marker:
        json.dump(metadata, marker)
    with metadata_path.open('x', encoding='utf-8') as out:
        json.dump(metadata, out)
    print(json.dumps(metadata))


if __name__ == '__main__':
    main()
