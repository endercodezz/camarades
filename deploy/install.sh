#!/bin/sh
# Camarades installer and updater for a Linux server with Docker.
#
#   curl -fsSL https://github.com/OWNER/REPO/releases/latest/download/install.sh | sudo sh -s -- gw.example.com
#   sudo sh /opt/camarades/install.sh update
#   sudo sh /opt/camarades/install.sh rollback
#
# update saves a database dump and the deployment files to backups/ first;
# rollback restores the newest of those copies. CAMARADES_SKIP_BACKUP=1 skips
# the copy, CAMARADES_YES=1 answers yes to questions.
#
# An update replaces the deployment files. Put your own Compose changes into
# compose.override.yaml: Compose reads it and this script never touches it.
#
# The release workflow replaces __REPOSITORY__ with the publishing repository,
# so a fork installs and updates from its own releases.
set -eu

REPOSITORY="${CAMARADES_REPOSITORY:-__REPOSITORY__}"
DIR="${CAMARADES_DIR:-/opt/camarades}"

say() { printf '%s\n' "$*"; }
die() {
	printf 'Error: %s\n' "$*" >&2
	exit 1
}

usage() {
	say "Usage: install.sh DOMAIN    install or reconfigure Camarades for DOMAIN"
	say "       install.sh update    back up, then update to the latest release"
	say "       install.sh rollback  restore the database and files saved by the last update"
	exit 2
}

[ $# -eq 1 ] || usage
action=$1
[ "$(id -u)" = 0 ] || die "run as root, for example with sudo"
case "$REPOSITORY" in
*/*) ;;
*) die "set CAMARADES_REPOSITORY=owner/name" ;;
esac
command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"

if [ "$action" != update ] && [ "$action" != rollback ]; then
	domain=$action
	printf '%s' "$domain" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$|^localhost$' ||
		die "expected a domain name such as gw.example.com"
fi

need_docker() {
	if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
		return
	fi
	say "Docker Engine with Compose v2 is required."
	answer=n
	if [ "${CAMARADES_YES:-}" = 1 ]; then
		answer=y
	elif [ -r /dev/tty ]; then
		printf 'Install Docker with the official script from https://get.docker.com? [y/N] ' >/dev/tty
		read -r answer </dev/tty || answer=n
	fi
	case "$answer" in
	y | Y | yes) curl -fsSL https://get.docker.com | sh ;;
	*) die "install Docker and run this command again" ;;
	esac
	docker compose version >/dev/null 2>&1 || die "Docker Compose v2 is not available"
}

latest() {
	curl -fsSL -H 'Accept: application/vnd.github+json' "https://api.github.com/repos/$REPOSITORY/releases/latest" |
		sed -n 's/.*"tag_name" *: *"v\{0,1\}\([^"]*\)".*/\1/p' | head -n 1
}

# fetch VERSION unpacks the deployment bundle of that release into $DIR.
fetch() {
	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
	if [ -n "${CAMARADES_BUNDLE:-}" ]; then
		cp "$CAMARADES_BUNDLE" "$work/camarades-deploy.tar.gz"
	else
		base="https://github.com/$REPOSITORY/releases/download/v$1"
		curl -fsSL "$base/camarades-deploy.tar.gz" -o "$work/camarades-deploy.tar.gz" || die "cannot download release v$1"
		curl -fsSL "$base/SHA256SUMS" -o "$work/SHA256SUMS" || die "cannot download checksums of v$1"
		(cd "$work" && grep ' camarades-deploy.tar.gz$' SHA256SUMS | sha256sum -c - >/dev/null) || die "checksum mismatch"
	fi
	mkdir -p "$DIR"
	chmod 755 "$DIR"
	keep_modified
	tar -xzf "$work/camarades-deploy.tar.gz" -C "$DIR" --no-same-owner
	(cd "$DIR" && sha256sum $BUNDLED >"$SUMS")
}

# Files of the release bundle, and their checksums as they were installed.
BUNDLED="compose.yaml Caddyfile bootstrap.sh database.sh install.sh"
SUMS=.installed.sha256
# Deployment files kept with each backup, so a rollback restores the exact stack.
FILES="$BUNDLED $SUMS"
KEEP=5

# keep_modified saves files the operator edited before a release replaces them.
# Releases up to 0.1.0 left no checksums: then only the update backup has them.
keep_modified() {
	[ -f "$DIR/compose.yaml" ] || return 0
	if [ ! -f "$DIR/$SUMS" ]; then
		say "Files in $DIR are replaced by the new release. If you edited them, take your changes from the backup."
		return 0
	fi
	saved="$DIR/modified-$(date -u +%Y%m%dT%H%M%SZ)"
	for file in $BUNDLED; do
		[ -f "$DIR/$file" ] || continue
		if ! (cd "$DIR" && grep "[ *]$file\$" "$SUMS" | sha256sum -c - >/dev/null 2>&1); then
			mkdir -p "$saved"
			cp -p "$DIR/$file" "$saved/"
			say "WARNING: $file was edited and is replaced by the new release. Your version: $saved/$file"
		fi
	done
	if [ -d "$saved" ]; then
		say "Move Compose changes to $DIR/compose.override.yaml: updates keep that file."
	fi
}

# up starts the stack. When a port is busy, Docker leaves the proxy container
# without a network, and the next start would report it as running. Remove it.
up() {
	docker compose up -d --wait --pull missing --remove-orphans && return
	docker compose rm --stop --force proxy >/dev/null 2>&1 || true
	return 1
}

# start brings the stack up. Docker may still hold a port of the container it
# replaces, so a failed first attempt is repeated once.
start() {
	up && return
	say "Starting again in 10 seconds"
	sleep 10
	up
}

confirm() {
	[ "${CAMARADES_YES:-}" = 1 ] && return
	answer=n
	if [ -r /dev/tty ]; then
		printf '%s [y/N] ' "$1" >/dev/tty
		read -r answer </dev/tty || answer=n
	fi
	case "$answer" in
	y | Y | yes) ;;
	*) die "cancelled" ;;
	esac
}

# backup KIND saves a verified database dump, .env and the deployment files into
# backups/KIND-TIME-vVERSION and keeps the newest $KEEP copies of that kind.
# Secrets stay in the secrets volume, which updates and rollbacks never touch.
backup() {
	current=$(sed -n 's/^CAMARADES_VERSION=//p' "$DIR/.env")
	target="$DIR/backups/$1-$(date -u +%Y%m%dT%H%M%SZ)-v${current:-unknown}"
	mkdir -p "$target.pending"
	chmod 700 "$DIR/backups" "$target.pending"
	(cd "$DIR" && docker compose up -d --wait db) || die "cannot start the database for a backup"
	if ! (cd "$DIR" && docker compose exec -T db pg_dump -U postgres -d camarades -Fc) >"$target.pending/camarades.dump" ||
		! (cd "$DIR" && docker compose exec -T db pg_restore --list) <"$target.pending/camarades.dump" >/dev/null; then
		rm -rf "$target.pending"
		die "database backup failed; nothing was changed"
	fi
	cp "$DIR/.env" "$target.pending/env"
	for file in $FILES; do
		[ ! -f "$DIR/$file" ] || cp "$DIR/$file" "$target.pending/"
	done
	mv "$target.pending" "$target"
	ls -1d "$DIR/backups/$1-"* 2>/dev/null | sort | awk -v keep="$KEEP" '{ line[NR] = $0 } END { for (i = 1; i <= NR - keep; i++) print line[i] }' |
		while read -r old; do rm -rf "$old"; done
	say "Backup of Camarades ${current:-unknown}: $target"
}

# rollback restores the newest update backup: files first, then the database.
# Changes made after that update are lost; they are saved to a rollback backup.
rollback() {
	source=$(ls -1d "$DIR/backups/update-"* 2>/dev/null | grep -v '\.pending$' | sort | tail -n 1)
	[ -n "$source" ] || die "no update backup in $DIR/backups"
	[ -s "$source/camarades.dump" ] && [ -s "$source/env" ] || die "incomplete backup $source"
	from=$(sed -n 's/^CAMARADES_VERSION=//p' "$DIR/.env")
	to=$(sed -n 's/^CAMARADES_VERSION=//p' "$source/env")
	say "Rollback from Camarades $from to $to using $source"
	say "Data changed since that update (requests, keys, settings) will be lost."
	confirm "Restore this backup?"
	backup rollback
	cd "$DIR"
	docker compose stop gateway proxy >/dev/null 2>&1 || true
	cp "$source/env" .env
	for file in $FILES; do
		[ ! -f "$source/$file" ] || cp "$source/$file" .
	done
	# Checksums of the newer release do not describe the restored files.
	[ -f "$source/$SUMS" ] || rm -f "$SUMS"
	docker compose up -d --wait db
	# Recreate the database: objects of newer migrations must not survive.
	docker compose exec -T db psql -q -U postgres -d postgres -v ON_ERROR_STOP=1 \
		-c 'DROP DATABASE camarades WITH (FORCE)' -c 'CREATE DATABASE camarades'
	docker compose exec -T db psql -q -U postgres -d camarades -v ON_ERROR_STOP=1 \
		-c 'GRANT CONNECT ON DATABASE camarades TO camarades' -c 'GRANT USAGE, CREATE ON SCHEMA public TO camarades'
	docker compose exec -T db pg_restore -U postgres -d camarades --exit-on-error --no-owner --role=camarades <"$source/camarades.dump"
	start
	say "Camarades $to is running again. The copy made before the rollback is in $DIR/backups."
}

# set_env KEY VALUE writes one setting to $DIR/.env and keeps the others.
set_env() {
	if grep -q "^$1=" "$DIR/.env"; then
		sed -i "s|^$1=.*|$1=$2|" "$DIR/.env"
	else
		printf '%s=%s\n' "$1" "$2" >>"$DIR/.env"
	fi
}

need_docker
fresh=1
[ -f "$DIR/.env" ] && fresh=0
if [ "$fresh" = 1 ] && { [ "$action" = update ] || [ "$action" = rollback ]; }; then
	die "nothing is installed in $DIR"
fi
umask 077
if [ "$action" = rollback ]; then
	rollback
	exit 0
fi

version=${CAMARADES_VERSION:-}
[ -n "$version" ] || version=$(latest)
[ -n "$version" ] || die "cannot find a published release of $REPOSITORY"
say "Installing Camarades $version from $REPOSITORY into $DIR"
if [ "$action" = update ] && [ "${CAMARADES_SKIP_BACKUP:-}" != 1 ]; then
	# Migrations only go forward; this copy is the way back.
	backup update
fi
fetch "$version"

umask 077
touch "$DIR/.env"
[ "$action" = update ] || set_env DOMAIN "$domain"
# Keep an image the operator chose in .env unless one is given explicitly.
if [ -n "${CAMARADES_IMAGE:-}" ] || ! grep -q '^CAMARADES_IMAGE=' "$DIR/.env"; then
	set_env CAMARADES_IMAGE "${CAMARADES_IMAGE:-ghcr.io/$(printf '%s' "$REPOSITORY" | tr 'A-Z' 'a-z')}"
fi
set_env CAMARADES_VERSION "$version"
set_env UPDATE_REPOSITORY "$REPOSITORY"
domain=$(sed -n 's/^DOMAIN=//p' "$DIR/.env")

cd "$DIR"
start

say ""
if [ "$fresh" = 1 ]; then
	password=$(docker compose exec -T gateway camarades init-admin admin) || die "could not create the administrator"
	say "Administrator login: admin"
	say "Password (shown once, save it in a password manager): $password"
	say "Sign in at https://$domain and enable two-factor authentication."
	say ""
fi
say "Camarades $version is running at https://$domain"
say "Update later with: sudo sh $DIR/install.sh update"
[ "$action" != update ] || say "Undo this update with: sudo sh $DIR/install.sh rollback"
