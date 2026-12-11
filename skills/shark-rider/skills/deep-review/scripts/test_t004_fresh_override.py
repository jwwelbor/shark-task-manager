import json
import unittest

from adaptive_review import _attach_carry_plan


class FreshOverrideTest(unittest.TestCase):
    def test_tc003_direct_inspection_takes_precedence_over_eligible_carry(self):
        packet = {'a': {'reviewed_files': ['fresh.go', 'eligible.go'],
                        'cross_file_fresh': True, 'findings': []}}
        plan = {'a': [{'path': 'eligible.go'}, {'path': 'carried.go'}]}
        result = json.loads(_attach_carry_plan(json.dumps(packet).encode(), json.dumps(plan).encode()))
        self.assertEqual(result['a']['reviewed_files'], ['fresh.go', 'eligible.go'])
        self.assertEqual(result['a']['carried_units'], [{'path': 'carried.go'}])

    def test_tc003_carry_does_not_invent_cross_file_review(self):
        packet = {'a': {'reviewed_files': ['fresh.go'], 'findings': []}}
        plan = {'a': [{'path': 'carried.go'}]}
        result = json.loads(_attach_carry_plan(json.dumps(packet).encode(), json.dumps(plan).encode()))
        self.assertNotIn('cross_file_fresh', result['a'])

    def test_tc003_malformed_inspection_list_remains_available_for_validation(self):
        packet = {'a': {'reviewed_files': [{'not': 'a path'}], 'findings': []}}
        plan = {'a': [{'path': 'carried.go'}]}
        try:
            result = json.loads(_attach_carry_plan(json.dumps(packet).encode(), json.dumps(plan).encode()))
        except TypeError:
            self.fail('malformed path must reach packet validation without crashing the writer')
        self.assertEqual(result['a']['reviewed_files'], [{'not': 'a path'}])
