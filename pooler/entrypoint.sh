#!/bin/sh
# Render PgBouncer's config and credentials from the environment, then run it.
# PGB_AUTH_PASSWORD, PGB_TLS_CERT and PGB_TLS_KEY arrive as ECS secrets from
# SSM; the control plane writes them (see api/internal/pooler).
set -eu

: "${PGB_DB_HOST:?}" "${PGB_DB_PORT:=5432}" "${PGB_AUTH_USER:?}" "${PGB_AUTH_PASSWORD:?}" "${PGB_TLS_CERT:?}" "${PGB_TLS_KEY:?}"
export PGB_DB_HOST PGB_DB_PORT PGB_AUTH_USER
export PGB_POOL_SIZE="${PGB_POOL_SIZE:-3}"
export PGB_RESERVE_POOL="${PGB_RESERVE_POOL:-1}"
export PGB_MAX_CLIENT_CONN="${PGB_MAX_CLIENT_CONN:-2000}"

case "$PGB_TLS_CERT" in PLACEHOLDER*|"") echo "pooler: TLS certificate not issued yet (control plane writes it at boot)"; exit 1 ;; esac

umask 077
printf '%s\n' "$PGB_TLS_CERT" > /tmp/tls.crt
printf '%s\n' "$PGB_TLS_KEY" > /tmp/tls.key
# The one credential PgBouncer holds: its own login for auth_query and stats.
printf '"%s" "%s"\n' "$PGB_AUTH_USER" "$PGB_AUTH_PASSWORD" > /tmp/userlist.txt
envsubst '${PGB_DB_HOST} ${PGB_DB_PORT} ${PGB_AUTH_USER} ${PGB_POOL_SIZE} ${PGB_RESERVE_POOL} ${PGB_MAX_CLIENT_CONN}' \
  < /etc/pgbouncer/pgbouncer.ini.tmpl > /tmp/pgbouncer.ini
unset PGB_AUTH_PASSWORD PGB_TLS_KEY PGB_TLS_CERT

exec pgbouncer /tmp/pgbouncer.ini
