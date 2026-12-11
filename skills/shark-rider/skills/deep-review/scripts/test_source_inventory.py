import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import source_inventory


@unittest.skipUnless(os.open in os.supports_dir_fd and hasattr(os, 'O_NOFOLLOW'), 'requires descriptor-relative open')
class SourceInventoryRaceTests(unittest.TestCase):
    def test_swapped_symlink_and_fifo_are_rejected(self):
        for kind in ('symlink', 'fifo'):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp) / 'root'
                root.mkdir()
                path = root / 'entry'
                path.write_text('original')
                outside = Path(tmp) / 'outside'
                outside.write_text('secret')
                root_fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY)
                original = os.stat
                swapped = False
                def stat_then_swap(*args, **kwargs):
                    nonlocal swapped
                    result = original(*args, **kwargs)
                    if not swapped and args[0] == b'entry':
                        swapped = True
                        path.unlink()
                        if kind == 'fifo':
                            os.mkfifo(path)
                        else:
                            path.symlink_to(outside)
                    return result
                try:
                    with mock.patch.object(source_inventory.os, 'stat', side_effect=stat_then_swap):
                        with self.assertRaises((OSError, ValueError)):
                            source_inventory._entry(root_fd, b'entry')
                finally:
                    os.close(root_fd)


class ConfinedInventoryArgumentTests(unittest.TestCase):
    def test_tc007_option_like_runtime_project_stays_positional(self):
        reply = mock.Mock(stdout='a' * 64 + '\n')
        with mock.patch.dict(os.environ, {'SHARK_REVIEW_INVENTORY_FORCE': '1'}), \
                mock.patch.object(source_inventory, 'run_bounded_git', return_value=reply) as run, \
                tempfile.TemporaryDirectory() as temp:
            source_inventory.source_inventory(temp, '--db')
        argv = run.call_args.args[0]
        self.assertEqual(['admin', 'review-source-inventory', '--'], argv[1:4])
        self.assertEqual('--db', argv[-1])

if __name__ == '__main__':
    unittest.main()
