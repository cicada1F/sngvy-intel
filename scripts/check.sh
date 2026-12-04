#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."

unformatted="$(find cmd internal -type f -name '*.go' -print0 | xargs -0 -r gofmt -l)"
if [ -n "$unformatted" ]; then
  printf '%s\n' "Go files need formatting:" "$unformatted" >&2
  exit 1
fi

go test ./...
go vet ./...
