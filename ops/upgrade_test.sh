#!/bin/sh
# upgrade_test.sh checks that an update from a published release keeps teams,
# accounts, API keys and models, that rollback returns to that release, and
# that the update works again afterwards. Run as root on a disposable host:
#
#   CAMARADES_DIR=/tmp/camarades sh ops/upgrade_test.sh VERSION RELEASE_DIR DIST_DIR IMAGE
#
# RELEASE_DIR holds install.sh and camarades-deploy.tar.gz of release VERSION,
# DIST_DIR the same files built from this checkout (ops/package.sh), IMAGE the
# locally built gateway image tagged "test". It installs on localhost and
# destroys nothing outside CAMARADES_DIR and its Compose project. The project
# gets its own name and subnet so a Camarades stack on the same host stays
# untouched; the script refuses to run if that project already exists.
set -eu
export COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-camarades-upgrade-test}"
export CAMARADES_SUBNET="${CAMARADES_SUBNET:-172.30.147.0/24}" CAMARADES_SUBNET6="${CAMARADES_SUBNET6:-fd4c:616d:6173::/64}"
export CAMARADES_PROXY_IP="${CAMARADES_PROXY_IP:-172.30.147.10}" CAMARADES_GATEWAY_IP="${CAMARADES_GATEWAY_IP:-172.30.147.20}"
version=$1
release=$(cd "$2" && pwd)
dist=$(cd "$3" && pwd)
image=$4
dir=${CAMARADES_DIR:?set CAMARADES_DIR}
key="sk-cm-$(printf '%064d' 0 | tr 0 c)"

fail() {
	printf 'upgrade test: %s\n' "$*" >&2
	exit 1
}
sql() { (cd "$dir" && docker compose exec -T db psql -qAt -U postgres -d camarades -v ON_ERROR_STOP=1 "$@"); }

wait_up() {
	proxy=$(cd "$dir" && docker compose port proxy 443)
	for _ in $(seq 60); do
		[ "$(curl -sk --connect-to "localhost:443:$proxy" -o /dev/null -w '%{http_code}' https://localhost/healthz || true)" = 204 ] && return
		sleep 2
	done
	fail "gateway did not become healthy"
}

# check verifies the data seeded on the old release, through SQL and the API.
check() {
	wait_up
	test "$(sql -c "SELECT daily FROM team WHERE name='Upgrade'")" = 500 || fail "$1: team lost"
	test "$(sql -c "SELECT role FROM accounts WHERE name='upgrade-member'")" = user || fail "$1: account lost"
	test "$(sql -c "SELECT count(*) FROM accounts WHERE role='admin'")" = 1 || fail "$1: administrator changed"
	test "$(sql -c "SELECT daily FROM api_keys WHERE name='upgrade-key'")" = 77 || fail "$1: API key lost"
	test "$(sql -c "SELECT upstream||'/'||daily FROM models WHERE name='upgrade-gpt'")" = gpt-5/300 || fail "$1: model lost"
	curl -sk --connect-to "localhost:443:$proxy" -H "Authorization: Bearer $key" https://localhost/v1/models | grep -q '"id":"upgrade-gpt"' ||
		fail "$1: API key no longer lists its model"
}

say() { printf '\n== %s\n' "$*"; }

[ -z "$(docker ps -aq --filter "label=com.docker.compose.project=$COMPOSE_PROJECT_NAME")" ] ||
	fail "Compose project $COMPOSE_PROJECT_NAME already exists; remove it or set COMPOSE_PROJECT_NAME"
[ ! -e "$dir" ] || fail "$dir already exists"

say "Install release $version"
install -D -m 644 "$(dirname "$0")/test-proxy.yaml" "$dir/compose.override.yaml"
CAMARADES_BUNDLE="$release/camarades-deploy.tar.gz" CAMARADES_VERSION="$version" sh "$release/install.sh" localhost >/dev/null
wait_up
sql <<SQL
INSERT INTO team(name,daily) VALUES('Upgrade',500);
INSERT INTO accounts(name,team_id,role,salt,password_hash)
 SELECT 'upgrade-member',t.id,'user',a.salt,a.password_hash FROM team t, accounts a WHERE t.name='Upgrade' AND a.role='admin';
INSERT INTO api_keys(name,digest,daily,account,team_id)
 SELECT 'upgrade-key',sha256(convert_to('$key','UTF8')),77,id,team_id FROM accounts WHERE name='upgrade-member';
INSERT INTO providers(name,base,protocol,secret) VALUES('Upgrade provider','https://api.openai.com/v1','openai','\x00');
INSERT INTO models(name,provider,team_id,daily,upstream)
 SELECT 'upgrade-gpt',p.id,t.id,300,'gpt-5' FROM providers p, team t WHERE p.name='Upgrade provider' AND t.name='Upgrade';
SQL
check "release $version"
# Compare migrations by count: a release may already hold every one of them.
old=$(sql -c "SELECT count(*) FROM camarades_migrations")
new=$(ls "$(dirname "$0")"/../internal/adapter/postgres/migrations/*.sql | wc -l)

# The installer of the new release performs the update, as README recommends.
say "Update to this build"
CAMARADES_BUNDLE="$dist/camarades-deploy.tar.gz" CAMARADES_IMAGE="$image" CAMARADES_VERSION=test sh "$dist/install.sh" update
ls "$dir"/backups/update-*-v"$version"/camarades.dump >/dev/null 2>&1 || fail "no backup made before the update"
check "after update"
test "$(sql -c "SELECT count(*) FROM camarades_migrations")" -eq "$new" || fail "new migrations not applied"

say "Roll back to $version"
CAMARADES_YES=1 sh "$dir/install.sh" rollback
grep -qx "CAMARADES_VERSION=$version" "$dir/.env" || fail "rollback kept the new version"
check "after rollback"
test "$(sql -c "SELECT count(*) FROM camarades_migrations")" -eq "$old" || fail "rollback kept the new schema"
ls "$dir"/backups/rollback-*-vtest/camarades.dump >/dev/null 2>&1 || fail "no backup made before the rollback"

say "Update again"
CAMARADES_BUNDLE="$dist/camarades-deploy.tar.gz" CAMARADES_IMAGE="$image" CAMARADES_VERSION=test sh "$dist/install.sh" update
check "after second update"
say "Update, rollback and repeated update keep the data"
