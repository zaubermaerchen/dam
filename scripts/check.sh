#!/bin/sh
# Fast local checks for a Go change. CI remains the merge gate and also covers
# the race detector and the other platforms.
set -eu

cd "$(dirname "$0")/.."

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	printf 'gofmt needed:\n%s\n' "$unformatted" >&2
	exit 1
fi

go vet ./...
go test ./...
