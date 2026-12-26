#!/bin/sh
# Copies the files that contract_test.go checks the SDK against, of one Open Streamer release.
set -eu
[ $# -eq 1 ] || { echo "usage: $0 v2.x.y" >&2; exit 2; }
cd "$(dirname "$0")/.."
raw="https://raw.githubusercontent.com/ntt0601zcoder/open-streamer/$1"
curl -fsSL -o testdata/openapi.json "$raw/internal/api/openapi.json"
curl -fsSL -o testdata/events.md "$raw/docs/reference/events.md"
