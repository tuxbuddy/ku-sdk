#!/usr/bin/env bash
# Verify the same consumer against both published modules, outside any workspace.
set -euo pipefail
export GOWORK=off
cd "$(dirname "$0")"
out=${1:?provide a new output directory}
mkdir -- "$out"
out=$(cd -- "$out" && pwd)

build() (
  cd "$1"
  go mod tidy -diff
  go mod verify
  go test -mod=readonly -count=1 ./...
  go build -mod=readonly -o "$out/$2" .
  go version -m "$out/$2" | awk -v module="$3" -v version="$4" '
    $1 == "=>" { replaced = 1 }
    $1 == "dep" && $2 ~ /^github\.com\/tuxbuddy\/(ku|kubuddy)-sdk\/go$/ {
      count++
      if ($2 == module && $3 == version && $4 ~ /^h1:/) { print; found = 1 }
    }
    END { exit !(count == 1 && found && !replaced) }
  '
)

build current current github.com/tuxbuddy/kubuddy-sdk/go v0.10.2

# Keep a single source tree. Only the legacy module name, version and sums differ.
legacy=$(mktemp -d)
trap 'rm -rf -- "$legacy"' EXIT
for file in current/*.go; do
  sed 's|github.com/tuxbuddy/kubuddy-sdk/go/|github.com/tuxbuddy/ku-sdk/go/|g' "$file" > "$legacy/${file##*/}"
done
sed 's|github.com/tuxbuddy/kubuddy-sdk/go v0.10.2|github.com/tuxbuddy/ku-sdk/go v0.10.1|' current/go.mod > "$legacy/go.mod"
awk '
  NR == FNR { sums[++n] = $0; next }
  $1 == "github.com/tuxbuddy/kubuddy-sdk/go" { print sums[++i]; next }
  { print }
  END { exit !(n == 2 && i == n) }
' legacy.sum current/go.sum > "$legacy/go.sum"
build "$legacy" legacy github.com/tuxbuddy/ku-sdk/go v0.10.1
