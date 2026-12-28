import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("phase6_capture", Path(__file__).with_name("go-first-phase6.py"))
capture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(capture)


def events(name, count=1):
    return [{"Package": "test/fixture", "Test": name, "Action": action}
            for _ in range(count) for action in ("run", "pass")]


class CaptureTests(unittest.TestCase):
    def counts(self, records, repetitions=1):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "events.jsonl"
            path.write_text("\n".join(json.dumps(record) for record in records) + "\n")
            return capture.test_counts(path, repetitions)

    def test_slashes_without_intermediate_parent_events(self):
        result = self.counts(events("TestMatrix") + events("TestMatrix/V1/uni") + events("TestMatrix/V2/bi"))
        self.assertEqual((result["top_level"], result["leaves"]), (1, 2))

    def test_explicit_and_implicit_ancestors(self):
        result = self.counts(events("TestMatrix") + events("TestMatrix/V1") + events("TestMatrix/V1/uni") + events("TestMatrix/V1/bi") + events("TestOther"))
        self.assertEqual((result["top_level"], result["leaves"]), (2, 3))

    def test_names_are_paths_not_arbitrary_prefixes(self):
        result = self.counts(events("TestA") + events("TestAB"))
        self.assertEqual(result["leaves"], 2)

    def test_examples_are_not_count_repeated(self):
        result = self.counts(events("TestMatrix", 20) + events("TestMatrix/V1/uni", 20) + events("Example_demo"), 20)
        self.assertEqual((result["top_level"], result["leaves"]), (21, 21))

    def test_skip_and_package_failure_are_rejected(self):
        for action in ("skip", "fail"):
            with self.subTest(action=action), self.assertRaises(ValueError):
                self.counts(events("TestOne") + [{"Package": "test/fixture", "Action": action}])

    def test_missing_result_and_wrong_repetition_are_rejected(self):
        with self.assertRaises(ValueError):
            self.counts(events("TestOne")[:-1])
        with self.assertRaises(ValueError):
            self.counts(events("TestOne"), 20)


if __name__ == "__main__":
    unittest.main()
