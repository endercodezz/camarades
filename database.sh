#!/bin/sh
set -eu
APP_PASSWORD="$(cat /run/dbkey/password)" psql -v ON_ERROR_STOP=1 -U postgres -d camarades <<'SQL'
\getenv password APP_PASSWORD
CREATE ROLE camarades LOGIN PASSWORD :'password' NOSUPERUSER NOCREATEDB NOCREATEROLE;
GRANT CONNECT ON DATABASE camarades TO camarades;
GRANT USAGE, CREATE ON SCHEMA public TO camarades;
SQL
