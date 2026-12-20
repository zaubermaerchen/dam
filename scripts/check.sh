#!/bin/sh
# Fast local checks for a Go change. CI remains the merge gate and also covers
# the race detector and the other platforms.
set -eu

cd "$(dirname "$0")/.."

# `gofmt -l .` would also check other worktrees below this one, such as
# .claude/worktrees, so ask git for the files. Deleted ones are still listed.
# The first call is there to fail: a pipeline hides an error from git.
git ls-files --cached --others --exclude-standard -- '*.go' >/dev/null
unformatted=$(git ls-files -z --cached --others --exclude-standard -- '*.go' |
	xargs -0 sh -c 'for f; do shift; [ ! -f "$f" ] || set -- "$@" "$f"; done
		[ "$#" -eq 0 ] || gofmt -l -- "$@"' sh)
if [ -n "$unformatted" ]; then
	printf 'gofmt needed:\n%s\n' "$unformatted" >&2
	exit 1
fi

go vet ./...
go test ./...
