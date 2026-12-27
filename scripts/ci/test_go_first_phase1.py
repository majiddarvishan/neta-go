import importlib.util
from pathlib import Path
import tempfile
import unittest
from unittest import mock

SPEC = importlib.util.spec_from_file_location("phase1_capture", Path(__file__).with_name("go-first-phase1.py"))
CAPTURE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(CAPTURE)


class WorkingSnapshotTests(unittest.TestCase):
    def test_deleted_build_inputs_do_not_survive_head_overlay(self):
        names = ["old.go", "go.mod", "go.sum", "Makefile", "scripts/ci/check.sh", "testdata/golden.txt"]
        with tempfile.TemporaryDirectory() as temporary:
            root, working = Path(temporary) / "root", Path(temporary) / "working"
            root.mkdir()
            working.mkdir()
            for name in names + ["design/history.md"]:
                path = working / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("HEAD\n")
            with mock.patch.object(CAPTURE, "ROOT", root), mock.patch.object(CAPTURE, "git", return_value="\0".join(names).encode()):
                CAPTURE.overlay_inputs(working)
            self.assertEqual(CAPTURE.inventory(working), {})
            self.assertEqual((working / "design/history.md").read_text(), "HEAD\n")

    def test_modified_and_untracked_suite_inputs_are_copied(self):
        names = ["runtime.go", "test/phase1/new_test.go", "scripts/ci/new.py", "testdata/new.txt", "go.mod", "Makefile"]
        with tempfile.TemporaryDirectory() as temporary:
            root, working = Path(temporary) / "root", Path(temporary) / "working"
            root.mkdir()
            working.mkdir()
            for name in names:
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("working input\n")
            (working / "runtime.go").write_text("HEAD\n")
            with mock.patch.object(CAPTURE, "ROOT", root), mock.patch.object(CAPTURE, "git", return_value=("\0".join(names) + "\0").encode()):
                CAPTURE.overlay_inputs(working)
            self.assertEqual(CAPTURE.inventory(working), CAPTURE.inventory(root))
            self.assertEqual((root / "runtime.go").read_text(), "working input\n")

    def test_identity_is_order_independent_and_content_sensitive(self):
        self.assertEqual(CAPTURE.identity({"a": "1", "b": "2"}), CAPTURE.identity({"b": "2", "a": "1"}))
        self.assertNotEqual(CAPTURE.identity({"a": "1"}), CAPTURE.identity({"a": "2"}))


if __name__ == "__main__":
    unittest.main()
