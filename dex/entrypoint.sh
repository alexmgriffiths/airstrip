#!/usr/bin/env bash
# Render the Dex config from the environment, then run Dex. The database
# fields, Google credentials and the shared client secret all arrive as ECS
# secrets, so nothing sensitive is baked into the image or the config template.
set -euo pipefail

: "${DEX_ISSUER:?}" "${DEX_GOOGLE_ID:?}" "${DEX_GOOGLE_SECRET:?}"
export DEX_HTTP_ADDR="${DEX_HTTP_ADDR:-0.0.0.0:5556}"
export DEX_GRPC_ADDR="${DEX_GRPC_ADDR:-0.0.0.0:5557}"
export DEX_GOOGLE_REDIRECT="${DEX_GOOGLE_REDIRECT:-${DEX_ISSUER}/callback}"
# DEX_ALLOWED_DOMAIN (optional) pins sign-in to one Google Workspace domain;
# unset, any Google account can sign in to an app that requires it.
export DEX_HOSTED_DOMAINS=""
if [[ -n "${DEX_ALLOWED_DOMAIN:-}" ]]; then
  DEX_HOSTED_DOMAINS="$(printf '    hostedDomains:\n    - %s' "$DEX_ALLOWED_DOMAIN")"
  export DEX_HOSTED_DOMAINS
fi

envsubst < /etc/dex/config.tmpl.yaml > /etc/dex/config.yaml
exec dex serve /etc/dex/config.yaml
