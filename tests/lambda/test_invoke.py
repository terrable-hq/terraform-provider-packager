import io
import json
import stat
import tempfile
import threading
import unittest
import zipfile
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

import invoke


class InvocationTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.archive = self.root / "Example.zip"

    def write_zip(self, files):
        with zipfile.ZipFile(self.archive, "w") as package:
            for name, mode in files.items():
                info = zipfile.ZipInfo(name)
                info.external_attr = (stat.S_IFREG | mode) << 16
                package.writestr(info, b"fixture")

    def test_missing_upload_still_checks_other_cases(self):
        cases = json.loads((invoke.HERE / "cases.json").read_text())
        errors = io.StringIO()
        with redirect_stderr(errors):
            self.assertEqual(invoke.run(self.root, cases), 1)
        for name in cases:
            self.assertIn(f"{name}.zip", errors.getvalue())

    def test_different_images_overlap_and_one_failure_still_runs_every_zip(self):
        cases = {
            "Maven": {"image": "java"},
            "Gradle": {"image": "java"},
            "Node": {"image": "node"},
        }
        started = threading.Barrier(2, timeout=5)

        def check(archive, case):
            if archive.stem in ("Maven", "Node"):
                started.wait()
            if archive.stem == "Maven":
                raise ValueError("bad response")
            return "ok"

        errors, output = io.StringIO(), io.StringIO()
        with patch("invoke.invoke", side_effect=check) as call, redirect_stderr(errors), redirect_stdout(output):
            self.assertEqual(invoke.run(self.root, cases), 1)
        self.assertCountEqual([args.args[0].stem for args in call.call_args_list], cases)
        self.assertIn("Maven: bad response", errors.getvalue())
        self.assertIn("Gradle (", output.getvalue())
        self.assertIn("Node (", output.getvalue())

    def test_requires_original_executable_mode(self):
        self.write_zip({"bootstrap": 0o644})
        with self.assertRaisesRegex(ValueError, "0755"):
            invoke.extract(self.archive, self.root, {"files": {"bootstrap": "0755"}})

    def test_extra_files_require_opt_in_and_are_extracted(self):
        self.write_zip({"handler": 0o644, "lib/helper": 0o644})
        case = {"files": {"handler": "0644"}}
        with self.assertRaisesRegex(ValueError, "unexpected ZIP file"):
            invoke.extract(self.archive, self.root, case)
        case["allow_extra_files"] = True
        invoke.extract(self.archive, self.root, case)
        self.assertEqual((self.root / "lib/helper").read_bytes(), b"fixture")

    def test_rejects_unsafe_path_even_for_extra_files(self):
        self.write_zip({"handler": 0o644, "../unexpected": 0o644})
        with self.assertRaisesRegex(ValueError, "invalid ZIP path"):
            invoke.extract(self.archive, self.root, {"files": {"handler": "0644"}, "allow_extra_files": True})

    @patch("invoke.subprocess.run")
    def test_wrong_response_fails_even_with_success_status(self, run):
        self.write_zip({"handler": 0o644})
        case = {
            "files": {"handler": "0644"},
            "image": "public.ecr.aws/lambda/example:1@sha256:" + "a" * 64,
            "handler": "./example/handler.py >> handler.run",
            "expected_handler": "handler.run",
            "language": "example",
        }
        run.return_value.stdout = b'{"statusCode": 200, "body": "wrong"}'
        with self.assertRaisesRegex(ValueError, "unexpected Lambda response"):
            invoke.invoke(self.archive, case)
        self.assertEqual(run.call_args.args[0][-1], "handler.run")
