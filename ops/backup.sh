#!/bin/sh
# Run from the Compose project root. Use an encrypted off-host mount.
set -eu
umask 077
dir=${1:?supply backup directory}
mkdir -p "$dir"
file="$dir/camarades-$(date -u +%Y%m%dT%H%M%SZ).dump"
tmp=$(mktemp "$dir/.pending.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT
docker compose exec -T db pg_dump -U postgres -d camarades -Fc > "$tmp"
docker compose exec -T db pg_restore --list < "$tmp" > /dev/null
mv "$tmp" "$file"
find "$dir" -maxdepth 1 -type f -name 'camarades-????????T??????Z.dump' -mtime +13 -delete
