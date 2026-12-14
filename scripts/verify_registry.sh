#!/usr/bin/env bash
set -euo pipefail

version=${1-}
if [[ $# -ne 1 || ! $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "Usage: $0 MAJOR.MINOR.PATCH" >&2
  exit 2
fi

workdir=$(mktemp -d)
trap 'rm -rf -- "$workdir"' EXIT
cd "$workdir"

# Exercise a new consumer without any local provider mirrors or caches.
unset TF_DATA_DIR TF_PLUGIN_CACHE_DIR TF_CLI_ARGS TF_CLI_ARGS_init
export TF_CLI_CONFIG_FILE="$PWD/direct.tfrc" CHECKPOINT_DISABLE=1
printf 'provider_installation {\n  direct {}\n}\n' > "$TF_CLI_CONFIG_FILE"
cat > main.tf <<EOF
terraform {
  required_providers {
    packager = {
      source  = "terrable-hq/packager"
      version = "= $version"
    }
  }
}
EOF

registry_ready() {
  curl -fsS --max-time 10 https://registry.terraform.io/v1/providers/terrable-hq/packager/versions |
    jq -e --arg version "$version" '
      any(.versions[];
        .version == $version and .protocols == ["6.0"] and
        ([.platforms[] | .os + "_" + .arch] | sort) == [
          "darwin_amd64", "darwin_arm64", "linux_amd64",
          "linux_arm64", "windows_amd64", "windows_arm64"
        ])
    ' >/dev/null
}

# Registry metadata can appear before the download and signature are ready.
for attempt in {1..20}; do
  if (( attempt > 1 )); then sleep 15; fi
  echo "Checking terrable-hq/packager $version on the Terraform Registry ($attempt/20)"
  if registry_ready && terraform init -backend=false -input=false -no-color; then
    exit 0
  fi
done

echo "Could not verify all six protocol 6.0 packages and install $version. Check Registry ingestion and retry verification without moving the tag." >&2
exit 1
