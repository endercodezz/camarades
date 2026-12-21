#!/bin/sh
# The Dockerfile sets the Go and Node versions of the project. This prints them
# for CI and fails when the other places disagree.
set -eu
cd "$(dirname "$0")/.."
one() { sort -u | awk '{ print } END { exit NR != 1 }' || { echo "Dockerfile uses several versions of $1" >&2; exit 1; }; }
go=$(sed -n 's/^FROM .*golang:\([0-9.]*\)-.*/\1/p' Dockerfile | one Go)
node=$(sed -n 's/^FROM .*node:\([0-9.]*\)-.*/\1/p' Dockerfile | one Node)
tests=$(sed -n 's/.*image: golang:\([0-9.]*\)$/\1/p' compose.test.yaml)
if [ "$tests" != "$go" ]; then
	echo "compose.test.yaml uses Go $tests, the Dockerfile $go" >&2
	exit 1
fi
echo "go=$go"
echo "node=$node"
