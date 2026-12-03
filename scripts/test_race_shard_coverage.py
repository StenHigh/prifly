"""Race selection must match the JSON results from executing a CI shard."""

import importlib.util
import json
from pathlib import Path
import tempfile
import unittest


spec = importlib.util.spec_from_file_location("test_shard", Path(__file__).with_name("test-shard.py"))
sharder = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sharder)


class RaceShardCoverage(unittest.TestCase):
    def test_detects_wrong_repeated_and_missing_test_results(self):
        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory, "race.jsonl")
            cases = (
                (("TestA", "TestB", "TestA/subtest"), True),
                (("TestA", "TestC"), False),
                (("TestA", "TestA"), False),
                (("TestA",), False),
            )
            for names, matches in cases:
                with self.subTest(names=names):
                    log.write_text("".join(json.dumps({"Action": "pass", "Test": name}) + "\n"
                                           for name in names), encoding="utf-8")
                    if matches:
                        sharder.check_log(log, ["TestA", "TestB"])
                    else:
                        with self.assertRaises(SystemExit):
                            sharder.check_log(log, ["TestA", "TestB"])
