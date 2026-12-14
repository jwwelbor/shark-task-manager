"""Isolated subprocess environment helpers for deep-review Python tests."""
import os
import unittest
from unittest import mock


def clean_review_env(tmpdir=None, base_env=None, **overrides):
    """Strip inherited REVIEW_* and DEEP_REVIEW_* variables before merging overrides."""
    source = os.environ if base_env is None else base_env
    env = {
        key: value for key, value in source.items()
        if not key.startswith('REVIEW_') and not key.startswith('DEEP_REVIEW_')
    }
    if tmpdir is not None:
        env['TMPDIR'] = str(tmpdir)
    for key, value in overrides.items():
        if value is None:
            env.pop(key, None)
        else:
            env[key] = str(value)
    return env


class IsolatedReviewTestCase(unittest.TestCase):
    """TestCase base that strips inherited REVIEW_* and DEEP_REVIEW_* vars for each test."""

    def setUp(self):
        super().setUp()
        patcher = mock.patch.dict(os.environ, clean_review_env(), clear=True)
        patcher.start()
        self.addCleanup(patcher.stop)
