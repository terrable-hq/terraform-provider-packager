import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from release_version import plan


PLANNER = Path(__file__).resolve().with_name("release_version.py")


class ReleaseVersionTests(unittest.TestCase):
    def setUp(self):
        repo = tempfile.TemporaryDirectory()
        self.addCleanup(repo.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(repo.name)
        self.git("init", "-q")
        self.git("config", "user.email", "test@example.invalid")
        self.git("config", "user.name", "Test")
        self.git("config", "commit.gpgsign", "false")
        self.git("config", "tag.gpgsign", "false")
        self.base = self.commit("initial", "README.md")
        self.git("tag", "-a", "v0.3.0", "-m", "Existing annotated tag")

    def git(self, *args):
        return subprocess.check_output(["git", *args], text=True).strip()

    def commit(self, value, path="VERSION"):
        if value is None:
            Path(path).unlink()
        else:
            Path(path).write_text(value)
        self.git("add", "--", path)
        self.git("commit", "-qm", "test")
        return self.git("rev-parse", "HEAD")

    def test_first_release_and_multi_commit_push(self):
        bump = self.commit("0.3.1\n")
        self.commit("unrelated", "main.go")
        self.assertEqual(plan(self.base), "0.3.1")
        self.assertEqual(plan(bump), "")

    def test_unchanged_version_after_publication(self):
        bump = self.commit("0.3.1")
        self.git("tag", "v0.3.1")
        self.commit("changed", "main.go")
        self.assertEqual(plan(bump), "")

    def test_manual_run_can_release_the_current_untagged_version(self):
        bump = self.commit("0.4.0\n")
        self.commit("new workflow", "release.yml")
        self.assertEqual(plan(bump), "")
        command = [sys.executable, str(PLANNER), "--manual"]
        self.assertEqual(subprocess.check_output(command, text=True), "version=0.4.0\n")
        self.git("tag", "v0.4.0")
        retry = subprocess.run(command, capture_output=True, text=True)
        self.assertNotEqual(retry.returncode, 0)
        self.assertIn("existing tag v0.4.0", retry.stderr)

    def test_manual_run_requires_a_valid_version_above_all_tags(self):
        with self.assertRaisesRegex(ValueError, "regular file"):
            plan(None)
        self.commit("0.4.0-preview")
        with self.assertRaisesRegex(ValueError, "MAJOR"):
            plan(None)
        self.commit("0.2.9")
        with self.assertRaisesRegex(ValueError, "existing tag"):
            plan(None)

    def test_two_prs_propose_the_same_version(self):
        base = self.commit("0.3.0\n")
        self.git("checkout", "-qb", "a")
        self.commit("first", "a.go")
        a = self.commit("0.4.0\n")
        self.assertEqual(plan(base, a), "0.4.0")
        self.git("checkout", "-qb", "b", base)
        self.commit("second", "b.go")
        b = self.commit("0.4.0\n")
        self.assertEqual(plan(base, b), "0.4.0")

        self.git("checkout", "-qb", "target", base)
        self.git("merge", "--squash", "a")
        self.git("commit", "-qm", "Merge A")
        main = self.git("rev-parse", "HEAD")
        self.assertEqual(plan(base), "0.4.0")

        # GitHub's test merge has no VERSION diff against main, but B still
        # proposes a bump. Catch the collision even before A creates its tag.
        self.git("checkout", "-qb", "test-merge")
        self.git("merge", "--no-ff", "-qm", "Test B", "b")
        with self.assertRaisesRegex(ValueError, "already has that version"):
            plan(main, b)
        self.assertEqual(plan(main), "")  # A push with no net change never publishes.

        self.git("tag", "v0.4.0", main)
        self.git("checkout", "-q", "b")
        self.git("merge", "-qm", "Update from main", main)
        updated = self.git("rev-parse", "HEAD")
        self.assertEqual(plan(main, updated), "")
        next_bump = self.commit("0.4.1\n")
        self.assertEqual(plan(main, next_bump), "0.4.1")

    def test_pr_behind_a_release_does_not_inherit_its_bump(self):
        base = self.commit("0.3.0\n")
        main = self.commit("0.4.0\n")
        self.git("checkout", "-qb", "feature", base)
        feature = self.commit("unrelated", "main.go")
        self.git("checkout", "--detach", "-q", main)
        self.git("merge", "--no-ff", "-qm", "Test feature", feature)
        self.assertEqual(plan(main, feature), "")

    def test_rejects_non_stable_versions_and_extra_lines(self):
        for value in ["", "v0.3.1", "0.03.1", "0.3", "0.3.1-rc.1", "0.3.1+build",
                      "0.3.1\nextra=1", "0.3.1\n\n", " 0.3.1", "0.3.1 "]:
            with self.subTest(value=value):
                self.commit(value)
                with self.assertRaisesRegex(ValueError, "MAJOR"):
                    plan(self.base)

    def test_deletion_and_symlink_fail(self):
        bump = self.commit("0.3.1")
        self.commit(None)
        with self.assertRaisesRegex(ValueError, "regular file"):
            plan(bump)
        Path("VERSION").symlink_to("README.md")
        self.git("add", "VERSION")
        self.git("commit", "-qm", "symlink")
        with self.assertRaisesRegex(ValueError, "regular file"):
            plan(bump)

    def test_rejects_duplicate_or_lower_than_existing_tag(self):
        for value in ["0.3.0", "0.2.99"]:
            self.commit(value)
            with self.assertRaisesRegex(ValueError, "existing tag"):
                plan(self.base)

    def test_numeric_order_and_full_version_bumps(self):
        self.git("tag", "v0.9.9")
        self.git("tag", "v10.0.0-alpha")
        for value in ["0.10.0", "1.0.0", "1.0.1"]:
            base = self.git("rev-parse", "HEAD")
            self.commit(value)
            self.assertEqual(plan(base), value)

    def test_cannot_reuse_or_decrease_unpublished_version(self):
        base = self.commit("0.5.0")
        for value in ["0.5.0\n", "0.4.0"]:
            self.commit(value)
            with self.assertRaisesRegex(ValueError, "base commit"):
                plan(base)

    def test_retry_reserved_tag_only_at_same_commit(self):
        self.commit("0.3.1")
        self.git("tag", "v0.3.1")
        self.assertEqual(plan(self.base), "0.3.1")
        self.commit("different", "main.go")
        with self.assertRaisesRegex(ValueError, "existing tag"):
            plan(self.base)
