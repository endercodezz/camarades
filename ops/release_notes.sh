#!/bin/sh
# release_notes.sh VERSION prints the CHANGELOG section of VERSION and the
# database migrations added since the previous tag. Needs the full Git history.
set -eu
version=$1
cd "$(dirname "$0")/.."
awk -v head="## [$version]" 'index($0, head) == 1 { on = 1; next } /^## \[/ { on = 0 } on' CHANGELOG.md | grep . ||
	{ echo "CHANGELOG.md has no section for $version" >&2; exit 1; }
previous=$(git tag --list 'v*' --sort=-v:refname | grep -vx "v$version" | grep -v -- - | head -n 1 || true)
[ -n "$previous" ] || exit 0
new=$(git diff --name-only --diff-filter=A "$previous" HEAD -- internal/adapter/postgres/migrations | sed 's|.*/||')
echo
if [ -z "$new" ]; then
	echo "Новых миграций базы нет."
else
	echo "Новые миграции базы после $previous. Они выполняются только вперёд; откат — это возврат к копии, сделанной перед обновлением:"
	echo
	printf '%s\n' "$new" | sed 's/.*/- `&`/'
fi
