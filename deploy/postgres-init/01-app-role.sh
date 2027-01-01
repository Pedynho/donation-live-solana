#!/bin/sh
# Runs once, when the Postgres volume is created. The app connects as donations_app, which is not
# a superuser: it only owns the donations database (finding 12 of docs/security-review-2027-01.md).
set -eu
: "${APP_DB_PASSWORD:?APP_DB_PASSWORD is required}"
psql -v ON_ERROR_STOP=1 -v app_pw="$APP_DB_PASSWORD" --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE donations_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'app_pw';
ALTER DATABASE donations OWNER TO donations_app;
REVOKE ALL ON DATABASE donations FROM PUBLIC;
GRANT CONNECT, TEMPORARY ON DATABASE donations TO donations_app;
SQL
