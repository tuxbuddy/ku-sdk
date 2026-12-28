#!/usr/bin/env bash
# Build the published SDK consumer with its own module and committed checksums.
set -euo pipefail
export GOWORK=off
cd "$(dirname "$0")"
out=${1:?provide a new output directory}
mkdir -- "$out"
out=$(cd -- "$out" && pwd)

cd current
go mod tidy -diff
go mod verify
go test -count=1 ./...
go build -mod=readonly -o "$out/current" .
go version -m "$out/current" | awk '
  $1 == "=>" { replaced = 1 }
  $1 == "dep" && $2 == "github.com/tuxbuddy/ku-sdk/go" && $3 == "v0.10.1" && $4 ~ /^h1:/ { print; found = 1 }
  END { exit !(found && !replaced) }
'
