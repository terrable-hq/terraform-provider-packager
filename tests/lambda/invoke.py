"""Validate and invoke the ZIPs captured from the AWS provider on one host."""

import json
import re
import stat
import subprocess
import sys
import tempfile
import time
import zipfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

HERE = Path(__file__).resolve().parent
INVOKE = """
    /lambda-entrypoint.sh "$1" >&2 &
    pid=$!
    trap 'kill "$pid" 2>/dev/null || true' EXIT
    curl --fail --silent --show-error --max-time 30 \\
      --retry 10 --retry-delay 1 --retry-connrefused --retry-max-time 30 \\
      --header "Content-Type: application/json" --data-binary @/tmp/event.json \\
      http://127.0.0.1:8080/2015-03-31/functions/function/invocations
"""


def extract(archive, root, case):
    required = case["files"]
    if not required:
        raise ValueError("no expected ZIP files")
    seen = set()
    with zipfile.ZipFile(archive) as package:
        for entry in package.infolist():
            name = entry.filename
            if name in seen or "\\" in name or set(name.split("/")) & {"", ".", ".."}:
                raise ValueError(f"duplicate or invalid ZIP path: {name!r}")
            seen.add(name)
            if name not in required and not case.get("allow_extra_files", False):
                raise ValueError(f"unexpected ZIP file: {name}")
            mode = entry.external_attr >> 16
            expected = int(required.get(name, "0644"), 8)
            if not stat.S_ISREG(mode) or stat.S_IMODE(mode) != expected:
                raise ValueError(f"expected regular {name} with mode {expected:04o}, got {mode:o}")
    missing = required.keys() - seen
    if missing:
        raise ValueError(f"missing ZIP files: {sorted(missing)}")
    # Preserve the original Unix modes. Never repair a broken bootstrap.
    subprocess.run(["unzip", "-q", str(archive.resolve()), "-d", str(root)], check=True)


def invoke(archive, case):
    image = case["image"]
    if not re.fullmatch(r"public\.ecr\.aws/lambda/[\w.:-]+@sha256:[0-9a-f]{64}", image):
        raise ValueError(f"expected a digest-pinned Lambda image, got {image!r}")
    with tempfile.TemporaryDirectory(dir="/tmp") as directory:
        root = Path(directory).resolve()
        extract(archive, root, case)
        mounts = ["--mount", f"type=bind,src={root},dst=/var/task,readonly"]
        if case.get("bootstrap"):
            mounts += ["--mount", f"type=bind,src={root}/bootstrap,dst=/var/runtime/bootstrap,readonly"]
        result = subprocess.run(
            [
                "docker", "run", "--rm", "--network=none", "--platform=linux/amd64",
                *mounts,
                "--mount", f"type=bind,src={HERE}/event.json,dst=/tmp/event.json,readonly",
                "--entrypoint", "/bin/sh", image, "-ec", INVOKE, "sh", case["expected_handler"],
            ],
            stdout=subprocess.PIPE, check=True,
        )
        response = json.loads(result.stdout)
        expected = "GET /v1/mailbox/messages from " + case["language"]
        if response.get("statusCode") != 200 or response.get("body") != expected:
            raise ValueError(f"unexpected Lambda response: {response}")
        return expected


def run_image(directory, cases):
    failures = 0
    for name, case in cases.items():
        start = time.monotonic()
        try:
            body = invoke(directory / f"{name}.zip", case)
            print(f"{name} ({time.monotonic() - start:.1f}s): 200 {body}", flush=True)
        except (OSError, ValueError, KeyError, zipfile.BadZipFile, subprocess.CalledProcessError) as exc:
            print(f"{name}: {exc}", file=sys.stderr)
            failures += 1
    return failures


def run(directory, cases):
    if not cases:
        raise ValueError("no deployment cases")
    # Pull different runtimes concurrently. Cases sharing an image reuse its
    # layers but still run in separate containers with their own ZIPs.
    by_image = {}
    for name, case in cases.items():
        by_image.setdefault(case.get("image"), {})[name] = case
    with ThreadPoolExecutor(max_workers=3) as pool:
        jobs = [pool.submit(run_image, directory, group) for group in by_image.values()]
        failures = sum(job.result() for job in jobs)
    return int(failures > 0)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(f"Usage: {sys.argv[0]} <directory of Lambda ZIPs>")
    sys.exit(run(Path(sys.argv[1]), json.loads((HERE / "cases.json").read_text())))
