#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Usage: $0 <function.zip>" >&2
  exit 2
fi

event="$(cd "$(dirname "$0")" && pwd -P)/event.json"
workdir="$(mktemp -d /tmp/packager-invoke.XXXXXXXX)"
trap 'rm -rf -- "$workdir"' EXIT
workdir="$(cd "$workdir" && pwd -P)"

# Extract the original Unix permissions so a broken ZIP fails before invocation.
python3 - "$1" <<'PY'
import stat, sys, zipfile

with zipfile.ZipFile(sys.argv[1]) as archive:
    if archive.namelist() != ["bootstrap"]:
        sys.exit("Expected only bootstrap at the ZIP root")
    mode = archive.getinfo("bootstrap").external_attr >> 16
    if not stat.S_ISREG(mode) or stat.S_IMODE(mode) != 0o755:
        sys.exit(f"Expected a regular bootstrap with mode 0755, got {oct(mode)}")
PY
unzip -q "$1" -d "$workdir"
test -x "$workdir/bootstrap"

# Use the pinned multi-architecture image so the emulator itself runs natively.
# The uploaded bootstrap is always x86-64. CI uses x86-64 Linux runners.
docker run --rm --network=none \
  --mount "type=bind,src=$workdir/bootstrap,dst=/var/runtime/bootstrap,readonly" \
  --mount "type=bind,src=$event,dst=/tmp/event.json,readonly" \
  --entrypoint /bin/sh \
  public.ecr.aws/lambda/provided:al2023@sha256:e2f0aab80f2658ad8d031653c809e3789be9991fbbe8d84e3ab2cb7308853d8b -ec '
    /lambda-entrypoint.sh bootstrap >&2 &
    pid=$!
    trap "kill $pid 2>/dev/null || true" EXIT
    curl --fail --silent --max-time 15 \
      --retry 5 --retry-delay 1 --retry-connrefused --retry-max-time 15 \
      --header "Content-Type: application/json" --data-binary @/tmp/event.json \
      http://127.0.0.1:8080/2015-03-31/functions/function/invocations ||
      { echo "Lambda emulator invocation failed" >&2; exit 1; }
  ' > "$workdir/response.json"

python3 -c '
import json, sys

response = json.load(sys.stdin)
if response.get("statusCode") != 200 or response.get("body") != "GET /v1/mailbox/messages from Rust":
    sys.exit(f"Unexpected Lambda response: {response}")
print(response["statusCode"], response["body"])
' < "$workdir/response.json"
