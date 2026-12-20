#!/bin/sh
# Camarades installer and updater for a Linux server with Docker.
#
#   curl -fsSL https://github.com/OWNER/REPO/releases/latest/download/install.sh | sudo sh -s -- gw.example.com
#   sudo sh /opt/camarades/install.sh update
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
	say "       install.sh update    update to the latest release"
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

if [ "$action" != update ]; then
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
	tar -xzf "$work/camarades-deploy.tar.gz" -C "$DIR" --no-same-owner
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
[ "$action" = update ] && [ "$fresh" = 1 ] && die "nothing is installed in $DIR"

version=${CAMARADES_VERSION:-}
[ -n "$version" ] || version=$(latest)
[ -n "$version" ] || die "cannot find a published release of $REPOSITORY"
say "Installing Camarades $version from $REPOSITORY into $DIR"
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
docker compose up -d --wait --pull missing --remove-orphans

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
