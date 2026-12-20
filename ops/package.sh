#!/bin/sh
# package.sh OWNER/REPO OUTDIR builds the release assets: install.sh, the
# deployment bundle and their checksums.
set -eu
repository=$1
out=$2
case "$repository" in */*) ;; *) echo "usage: package.sh OWNER/REPO OUTDIR" >&2; exit 2 ;; esac
root=$(cd "$(dirname "$0")/.." && pwd)
stage="$root/.tmp/package"
rm -rf "$stage"
mkdir -p "$stage"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$out"
sed "s|__REPOSITORY__|$repository|" "$root/deploy/install.sh" >"$stage/install.sh"
cp "$root/deploy/compose.yaml" "$root/ops/Caddyfile" "$root/bootstrap.sh" "$root/database.sh" "$stage/"
chmod 644 "$stage"/*
chmod 755 "$stage/install.sh"
tar -czf "$out/camarades-deploy.tar.gz" -C "$stage" --owner=0 --group=0 \
	compose.yaml Caddyfile bootstrap.sh database.sh install.sh
cp "$stage/install.sh" "$out/install.sh"
(cd "$out" && sha256sum camarades-deploy.tar.gz install.sh >SHA256SUMS)
