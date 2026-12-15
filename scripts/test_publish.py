"""Run the release workflow's Python steps offline, without any credentials."""
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import textwrap
import unittest


REPO = "terrable-hq/terraform-provider-packager"
WORKFLOWS = Path(__file__).resolve().parents[1] / ".github/workflows"
SHA = "a" * 40
TAG = "v0.3.1"
REF = "refs/tags/" + TAG
PREFIX = "terraform-provider-packager_" + TAG[1:]
SUMS = PREFIX + "_SHA256SUMS"
RESERVE = f"api --method POST repos/{REPO}/git/refs -f ref={REF} -f sha={SHA}"
PUBLISH = f"release create {TAG} --verify-tag --target {SHA} --title {TAG} --generate-notes"

GH = """#!/bin/sh
case "$*" in
    "api --paginate --slurp repos/$GH_REPO/releases?per_page=100")
        [ "$FAIL" != releases ] || exit 1
        echo "$RELEASES" ;;
    "api repos/$GH_REPO/git/matching-refs/tags/v$VERSION")
        [ "$FAIL" != refs ] || exit 1
        echo "$REFS" ;;
    "api --method POST "*)
        [ "$FAIL" != reserve ] || exit 1
        echo "$*" >> writes ;;
    *) echo "$*" >> writes ;;
esac
"""


def inline_step(name):
    workflow = WORKFLOWS / "release.yml"
    step = workflow.read_text().split(f"- name: {name}\n", 1)[1]
    block = step.split("shell: python\n        run: |\n", 1)[1]
    return textwrap.dedent(re.split(r"(?m)^ {0,8}\S", block, 1)[0])


def make_assets(root):
    assets = root / "release-assets"
    assets.mkdir()
    names = [f"{PREFIX}_{system}_{arch}.zip"
             for system in ("darwin", "linux", "windows") for arch in ("amd64", "arm64")]
    names.append(PREFIX + "_manifest.json")
    with (assets / SUMS).open("w") as sums:
        for name in names:
            content = name.encode()
            (assets / name).write_bytes(content)
            sums.write(f"{hashlib.sha256(content).hexdigest()}  {name}\n")
    return assets


class WorkflowTests(unittest.TestCase):
    def setUp(self):
        self.ci = (WORKFLOWS / "ci.yml").read_text()
        self.release = (WORKFLOWS / "release.yml").read_text()
        self.archives = (WORKFLOWS.parent / "actions/build-archives/action.yml").read_text()
        self.build, rest = self.release.split("\n  publish:\n", 1)
        self.publish, self.verify = rest.split("\n  verify:\n", 1)

    def test_full_ci_only_runs_on_pull_requests(self):
        self.assertIn("\n  pull_request:\n", self.ci)
        self.assertNotIn("\n  push:", self.ci)
        for job in ("checks", "lambda-package", "lambda-invoke", "release-snapshot"):
            self.assertIn(f"\n  {job}:\n", self.ci)
        self.assertNotIn("release.yml", self.ci)
        self.assertIn("\n  push:\n    branches: [main]", self.release)
        self.assertNotIn("\n  pull_request", self.release)
        jobs = self.release.split("\njobs:\n", 1)[1]
        self.assertCountEqual(re.findall(r"^  ([\w-]+):$", jobs, re.M), ["build", "publish", "verify"])
        self.assertNotIn("ci.yml", self.release)

    def test_release_planning_is_limited_to_main_and_explicit_manual_recovery(self):
        self.assertIn("\n  workflow_dispatch:", self.release)
        self.assertIn("github.ref == 'refs/heads/main'", self.build)
        self.assertIn(f"github.repository == '{REPO}'", self.build)
        self.assertIn('if [[ "$GITHUB_EVENT_NAME" == "workflow_dispatch" ]]', self.build)
        self.assertIn("scripts/release_version.py --manual", self.build)
        self.assertIn("BASE_SHA: ${{ github.event.before }}", self.build)
        self.assertIn('scripts/release_version.py "$BASE_SHA"', self.build)

    def test_only_a_planned_release_builds_and_publishes(self):
        for step in ("uses: ./.github/actions/build-archives", "name: Collect release assets", "id: upload"):
            self.assertIn(f"{step}\n        if: steps.plan.outputs.version != ''", self.build)
        self.assertIn("    needs: build\n    if: needs.build.outputs.version != ''", self.publish)
        self.assertIn("artifact_id: ${{ steps.upload.outputs.artifact-id }}", self.build)
        self.assertIn("artifact-ids: ${{ needs.build.outputs.artifact_id }}", self.publish)
        self.assertIn("    needs: [build, publish]", self.verify)

    def test_shared_archive_build_is_unsigned_and_leaves_tests_to_prs(self):
        self.assertIn("uses: ./.github/actions/build-archives", self.ci)
        self.assertIn("go test ./tests/release", self.ci)
        snapshot, versioned = self.archives.split("if: inputs.version != ''", 1)
        self.assertIn("if: inputs.version == ''", snapshot)
        self.assertIn("make release-snapshot", snapshot)
        self.assertIn("--skip=publish,sign", versioned)
        self.assertNotRegex(self.release + versioned, r"make (ci|test|release-snapshot)|go test")

    def test_only_publish_reads_the_environment_secrets(self):
        self.assertIn("    environment: publish\n", self.publish)
        self.assertNotIn("actions/checkout", self.publish)
        for job in (self.ci, self.archives, self.build, self.verify):
            self.assertNotIn("secrets.", job)
            self.assertNotIn("environment: publish", job)
        for name in ("GPG_PRIVATE_KEY", "PASSPHRASE", "RELEASE_APP_PRIVATE_KEY"):
            with self.subTest(secret=name):
                self.assertIn(f"${{{{ secrets.{name} }}}}", self.publish)


class AssetTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.assets = make_assets(self.root)
        self.archive = self.assets / (PREFIX + "_linux_amd64.zip")

    def check_assets(self, success=False, version=TAG[1:]):
        result = subprocess.run(
            [sys.executable, "-I", "-c", inline_step("Verify release assets")],
            cwd=self.root, env=dict(VERSION=version), capture_output=True,
        )
        self.assertEqual(result.returncode == 0, success, result.stderr)

    def test_valid_assets_must_match_requested_version(self):
        self.check_assets(success=True)
        self.check_assets(version="0.3.2")
        self.check_assets(version="0.3.1\n")

    def test_tampered_archive(self):
        self.archive.write_bytes(b"tampered")
        self.check_assets()

    def test_unexpected_file_or_missing_manifest(self):
        extra = self.assets / "unexpected"
        extra.touch()
        self.check_assets()
        extra.unlink()
        (self.assets / (PREFIX + "_manifest.json")).unlink()
        self.check_assets()

    def test_symlink_with_matching_bytes(self):
        outside = self.archive.rename(self.root / "outside")
        self.archive.symlink_to(outside)
        self.check_assets()

    def test_missing_duplicate_and_traversal_checksum_entries(self):
        sums = self.assets / SUMS
        first, rest = sums.read_text().split("\n", 1)
        for entry in ["", first + "\n" + first + "\n", first.replace("  ", "  ../") + "\n"]:
            with self.subTest(entry=entry):
                sums.write_text(entry + rest)
                self.check_assets()


class PublishTests(unittest.TestCase):
    def publish(self, *, releases=(), refs=(), fail="", success=False):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "gh").write_text(GH)
            (root / "gh").chmod(0o700)
            (root / "writes").touch()
            assets = make_assets(root)
            (assets / (SUMS + ".sig")).touch()
            files = [str(path.relative_to(root)) for path in assets.iterdir()]
            pages = [[dict(tag_name="v0.2.0", draft=False, prerelease=True)], releases]
            result = subprocess.run(
                [sys.executable, "-I", "-c", inline_step("Publish release")],
                cwd=root, capture_output=True,
                env=dict(PATH=directory, GH_REPO=REPO, GITHUB_SHA=SHA, VERSION=TAG[1:],
                         RELEASES=json.dumps(pages), REFS=json.dumps(refs), FAIL=fail),
            )
            self.assertEqual(result.returncode == 0, success, result.stderr)
            writes = (root / "writes").read_text().splitlines()
            if success:
                publish = writes.pop()
                self.assertTrue(publish.startswith(PUBLISH + " "), publish)
                self.assertCountEqual(publish[len(PUBLISH):].split(), files)
            else:
                self.assertEqual(writes, [])
            return writes

    def test_reserves_tested_commit_and_publishes_all_assets(self):
        other = dict(ref=REF + "0", object=dict(type="commit", sha="b" * 40))
        self.assertEqual(self.publish(refs=[other], success=True), [RESERVE])

    def test_only_reuses_orphan_tag_at_same_sha(self):
        ref = dict(ref=REF, object=dict(type="commit", sha=SHA))
        self.assertEqual(self.publish(refs=[ref], success=True), [])
        self.publish(refs=[dict(ref=REF, object=dict(type="tag", sha=SHA))])
        ref["object"]["sha"] = "b" * 40
        self.publish(refs=[ref])

    def test_rejects_existing_draft_equal_or_higher_release_on_later_page(self):
        cases = [(TAG, True, False), (TAG, False, True), ("v0.3.10", False, False)]
        for tag, draft, prerelease in cases:
            with self.subTest(tag=tag, draft=draft):
                self.publish(releases=[dict(tag_name=tag, draft=draft, prerelease=prerelease)])

    def test_failed_api_calls_never_authorize_follow_up_writes(self):
        for request in ("refs", "releases", "reserve"):
            with self.subTest(request=request):
                self.publish(fail=request)
