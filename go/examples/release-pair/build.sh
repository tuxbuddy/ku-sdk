#!/usr/bin/env bash
# Build outside the repository workspace without substituting a local SDK.
set -euo pipefail
export GOWORK=off
cd "$(dirname "$0")"
out=${1:?provide a new output directory}
mkdir "$out"
out=$(cd "$out" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT

# Same 0.6 API fixture, new Go import path. Preserve each historical go.mod.
sed 's|github.com/tuxbuddy/kubuddy-sdk/go|github.com/tuxbuddy/ku-sdk/go|g' current/main.go >"$scratch/main.go"
sed -e 's|example.com/consumer/current|example.com/consumer/renamed|' \
    -e 's|github.com/tuxbuddy/kubuddy-sdk/go v0.10.0|github.com/tuxbuddy/ku-sdk/go v0.10.1|' \
    current/go.mod >"$scratch/go.mod"
sed '/^github.com\/tuxbuddy\/kubuddy-sdk\/go /d' current/go.sum >"$scratch/go.sum"
cat >>"$scratch/go.sum" <<'SUMS'
github.com/tuxbuddy/ku-sdk/go v0.10.1 h1:XvPCro+pdcF8PJjyjM97v57Odg2o2vZfmxOC7Atq8rg=
github.com/tuxbuddy/ku-sdk/go v0.10.1/go.mod h1:cNNKsHiKVPM8f7Wid1ZjNOWfQl3hw7+bYIAfCHUtfZ4=
SUMS

build() (
  cd "$1"
  go mod download
  go mod verify
  go build -mod=readonly -o "$out/$2" .
  go version -m "$out/$2" | grep -E '(ku|kubuddy)-sdk/go[[:space:]]'
)
build legacy legacy
build current current
build "$scratch" renamed
