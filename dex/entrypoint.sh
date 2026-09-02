#!/usr/bin/env bash
# Render the Dex config from the environment, then run Dex. The database
# fields, Google credentials and the shared client secret all arrive as ECS
# secrets, so nothing sensitive is baked into the image or the config template.
set -euo pipefail

: "${DEX_ISSUER:?}" "${DEX_DB_HOST:?}" "${DEX_DB_NAME:?}" "${DEX_DB_USER:?}" "${DEX_DB_PASSWORD:?}"
: "${DEX_GOOGLE_ID:?}" "${DEX_GOOGLE_SECRET:?}"
export DEX_DB_PORT="${DEX_DB_PORT:-5432}"
export DEX_HTTP_ADDR="${DEX_HTTP_ADDR:-0.0.0.0:5556}"
export DEX_GRPC_ADDR="${DEX_GRPC_ADDR:-0.0.0.0:5557}"
export DEX_GOOGLE_REDIRECT="${DEX_GOOGLE_REDIRECT:-${DEX_ISSUER}/callback}"
export DEX_ALLOWED_DOMAIN="${DEX_ALLOWED_DOMAIN:-fufild.com}"

envsubst < /etc/dex/config.tmpl.yaml > /etc/dex/config.yaml
exec dex serve /etc/dex/config.yaml
