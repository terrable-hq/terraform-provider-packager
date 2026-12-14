#!/usr/bin/env bash
set -euo pipefail

script=$(dirname "$0")/verify_registry.sh
testdir=$(mktemp -d)
trap 'rm -rf -- "$testdir"' EXIT
export testdir

# Exercise the real jq filter across stale, incomplete, and finally ready responses.
curl() {
  [[ $* == *https://registry.terraform.io/v1/providers/terrable-hq/packager/versions ]] || return 1
  echo poll >> "$testdir/polls"
  local attempt
  attempt=$(wc -l < "$testdir/polls")
  jq -n --argjson n "$attempt" '
    {versions: [{
      version: (if $n == 1 then "0.3.10" else "0.3.1" end),
      protocols: [(if $n == 2 then "5.0" else "6.0" end)],
      platforms: [{os: ("linux", "darwin", "windows"), arch: ("amd64", "arm64")}]
    }]} | if $n == 3 then del(.versions[0].platforms[0]) else . end'
}

terraform() {
  echo init >> "$testdir/inits"
  [[ $* == "init "* && $* == *-backend=false* && $* == *-input=false* ]] || return 1
  grep -Eq 'source *= "terrable-hq/packager"' main.tf || return 1
  grep -Eq 'version *= "= 0\.3\.1"' main.tf || return 1
  grep -q 'direct {}' "$TF_CLI_CONFIG_FILE" || return 1
  # The first download fails even though the index is complete.
  [[ $(wc -l < "$testdir/inits") -gt 1 && ! -f "$testdir/offline" ]]
}

sleep() { :; }
export -f curl terraform sleep

if bash "$script" '0.3.1-preview' 2>/dev/null; then exit 1; fi
[[ ! -f "$testdir/polls" ]]
bash "$script" 0.3.1
[[ $(wc -l < "$testdir/polls") -eq 5 && $(wc -l < "$testdir/inits") -eq 2 ]]

touch "$testdir/offline"
if bash "$script" 0.3.1 >"$testdir/log" 2>&1; then exit 1; fi
grep -q 'retry verification' "$testdir/log"
echo "Registry checks passed"
