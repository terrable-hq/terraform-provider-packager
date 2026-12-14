#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 || ($1 != node && $1 != rust) ]]; then
  echo "Usage: $0 node|rust <function.zip>" >&2
  exit 2
fi

case "$1" in
  node)
    image=public.ecr.aws/lambda/nodejs:24@sha256:7380429e5d102e165114e712760dca3ed0a6902a5c1a2d6e6b6acd0d4d37e51d
    file=index.js
    mode=0644
    target=/var/task/index.js
    handler=index.handler
    language=Node.js
    ;;
  rust)
    image=public.ecr.aws/lambda/provided:al2023@sha256:e2f0aab80f2658ad8d031653c809e3789be9991fbbe8d84e3ab2cb7308853d8b
    file=bootstrap
    mode=0755
    target=/var/runtime/bootstrap
    handler=bootstrap
    language=Rust
    ;;
esac

event="$(cd "$(dirname "$0")" && pwd -P)/event.json"
workdir="$(mktemp -d /tmp/packager-invoke.XXXXXXXX)"
trap 'rm -rf -- "$workdir"' EXIT
workdir="$(cd "$workdir" && pwd -P)"

# Extract the original Unix permissions so a broken ZIP fails before invocation.
python3 - "$2" "$file" "$mode" <<'PY'
import stat, sys, zipfile

path, name, expected = sys.argv[1:]
with zipfile.ZipFile(path) as archive:
    if archive.namelist() != [name]:
        sys.exit(f"Expected only {name} at the ZIP root")
    mode = archive.getinfo(name).external_attr >> 16
    if not stat.S_ISREG(mode) or stat.S_IMODE(mode) != int(expected, 8):
        sys.exit(f"Expected a regular {name} with mode {expected}, got {oct(mode)}")
PY
unzip -q "$2" -d "$workdir"
if [[ $1 == rust ]]; then test -x "$workdir/bootstrap"; fi

# Run each uploaded handler unchanged in its pinned Lambda runtime image.
docker run --rm --network=none \
  --mount "type=bind,src=$workdir/$file,dst=$target,readonly" \
  --mount "type=bind,src=$event,dst=/tmp/event.json,readonly" \
  --entrypoint /bin/sh "$image" -ec '
    /lambda-entrypoint.sh "$1" >&2 &
    pid=$!
    trap "kill $pid 2>/dev/null || true" EXIT
    curl --fail --silent --max-time 15 \
      --retry 5 --retry-delay 1 --retry-connrefused --retry-max-time 15 \
      --header "Content-Type: application/json" --data-binary @/tmp/event.json \
      http://127.0.0.1:8080/2015-03-31/functions/function/invocations ||
      { echo "Lambda emulator invocation failed" >&2; exit 1; }
  ' sh "$handler" > "$workdir/response.json"

python3 -c '
import json, sys

response = json.load(sys.stdin)
if response.get("statusCode") != 200 or response.get("body") != "GET /v1/mailbox/messages from " + sys.argv[1]:
    sys.exit(f"Unexpected Lambda response: {response}")
print(response["statusCode"], response["body"])
' "$language" < "$workdir/response.json"
