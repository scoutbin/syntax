#!/usr/bin/env bash
# Runs the checks CI runs: formatting, vet and tests.
set -euo pipefail
cd "$(dirname "$0")/.."

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
  echo "Unformatted files:"
  echo "$unformatted"
  exit 1
fi
go vet ./...
go test ./...
