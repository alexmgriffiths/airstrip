#!/usr/bin/env bash
# Creates the control plane's and the identity broker's SecureString
# parameters as placeholders so the CDK stacks can reference them, then lets
# an operator fill them.
#
#   ./bootstrap-params.sh create   [--profile p]   # placeholders (idempotent, never overwrites)
#   ./bootstrap-params.sh set NAME [--profile p]   # prompt for a value and store it
#   ./bootstrap-params.sh status   [--profile p]   # which are still placeholders
#
# The GitHub App values (app id, key, webhook secret, OAuth client id and
# secret) are written by the control plane's own /setup/github flow once it
# is running; GOOGLE_* are the Dex broker's, for apps that require sign-in.
# STRIPE_* turn on billing (the payment gate): set both with `set`, or leave
# the placeholders and the control plane keeps the gate off. FEATURE_FLAGS is
# a JSON object of feature flag -> true/false (default "{}": the registry's
# defaults); the control plane re-reads it every minute. OTEL_EXPORTER_OTLP_HEADERS
# is the telemetry backend's request headers (SigNoz cloud:
# "signoz-ingestion-key=..."); the endpoint itself is the OTEL_ENDPOINT deploy
# variable, and without it the placeholder is ignored.
set -euo pipefail

PLATFORM="${PLATFORM:-airstrip}"
STAGE="${STAGE:-sandbox}"
PREFIX="/${PLATFORM}/${STAGE}/control-plane"
NAMES=(GITHUB_APP_ID GITHUB_APP_PRIVATE_KEY GITHUB_WEBHOOK_SECRET GITHUB_CLIENT_ID GITHUB_CLIENT_SECRET SESSION_SECRET STRIPE_SECRET_KEY STRIPE_PUBLISHABLE_KEY STRIPE_WEBHOOK_SECRET FEATURE_FLAGS OTEL_EXPORTER_OTLP_HEADERS)
DEX_PREFIX="/${PLATFORM}/${STAGE}/dex"
DEX_NAMES=(GOOGLE_CLIENT_ID GOOGLE_CLIENT_SECRET)
# The connection pooler's credential and TLS material live under a sibling
# prefix; the control plane fills them in at boot, the pooler tasks read them.
POOLER_PREFIX="/${PLATFORM}/${STAGE}/pooler"
POOLER_NAMES=(auth-password tls-cert tls-key ca-cert ca-key)
# The self-hosted telemetry backend's root password and metadata database
# string: the same arrangement, filled in by the control plane at boot.
TELEMETRY_PREFIX="/${PLATFORM}/${STAGE}/telemetry"
TELEMETRY_NAMES=(root-password meta-dsn)

cmd="${1:-}"; shift || true
AWS=(aws)
target=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --profile) AWS+=(--profile "$2"); shift 2 ;;
    *) target="$1"; shift ;;
  esac
done

case "$cmd" in
  create)
    for n in "${NAMES[@]}"; do
      if "${AWS[@]}" ssm get-parameter --name "$PREFIX/$n" >/dev/null 2>&1; then
        echo "exists   $PREFIX/$n"
      else
        value="PLACEHOLDER"
        if [[ "$n" == SESSION_SECRET ]]; then value="$(openssl rand -base64 48)"; fi
        # Feature flags: a JSON object of flag -> true/false; empty means the
        # defaults in api/internal/features. Re-read by the control plane
        # every minute, so `set FEATURE_FLAGS` needs no deploy.
        if [[ "$n" == FEATURE_FLAGS ]]; then value="{}"; fi
        "${AWS[@]}" ssm put-parameter --name "$PREFIX/$n" --type SecureString --value "$value" \
          --tags "Key=platform,Value=$PLATFORM" "Key=stage,Value=$STAGE" >/dev/null
        echo "created  $PREFIX/$n"
      fi
    done
    for n in "${DEX_NAMES[@]}"; do
      if "${AWS[@]}" ssm get-parameter --name "$DEX_PREFIX/$n" >/dev/null 2>&1; then
        echo "exists   $DEX_PREFIX/$n"
      else
        "${AWS[@]}" ssm put-parameter --name "$DEX_PREFIX/$n" --type SecureString --value "PLACEHOLDER" \
          --tags "Key=platform,Value=$PLATFORM" "Key=stage,Value=$STAGE" >/dev/null
        echo "created  $DEX_PREFIX/$n"
      fi
    done
    for n in "${POOLER_NAMES[@]}"; do
      if "${AWS[@]}" ssm get-parameter --name "$POOLER_PREFIX/$n" >/dev/null 2>&1; then
        echo "exists   $POOLER_PREFIX/$n"
      else
        "${AWS[@]}" ssm put-parameter --name "$POOLER_PREFIX/$n" --type SecureString --value "PLACEHOLDER" \
          --tags "Key=platform,Value=$PLATFORM" "Key=stage,Value=$STAGE" >/dev/null
        echo "created  $POOLER_PREFIX/$n"
      fi
    done
    for n in "${TELEMETRY_NAMES[@]}"; do
      if "${AWS[@]}" ssm get-parameter --name "$TELEMETRY_PREFIX/$n" >/dev/null 2>&1; then
        echo "exists   $TELEMETRY_PREFIX/$n"
      else
        "${AWS[@]}" ssm put-parameter --name "$TELEMETRY_PREFIX/$n" --type SecureString --value "PLACEHOLDER" \
          --tags "Key=platform,Value=$PLATFORM" "Key=stage,Value=$STAGE" >/dev/null
        echo "created  $TELEMETRY_PREFIX/$n"
      fi
    done ;;
  set)
    [[ -n "$target" ]] || { echo "usage: $0 set NAME" >&2; exit 1; }
    where="$PREFIX"
    case "$target" in GOOGLE_CLIENT_ID|GOOGLE_CLIENT_SECRET) where="$DEX_PREFIX" ;; esac
    if [[ "$target" == GITHUB_APP_PRIVATE_KEY ]]; then
      echo "Paste the PEM, then Ctrl-D:" >&2; value="$(cat)"
    else
      read -rsp "Value for $target: " value; echo >&2
    fi
    "${AWS[@]}" ssm put-parameter --name "$where/$target" --type SecureString --value "$value" --overwrite >/dev/null
    echo "updated  $where/$target" ;;
  status)
    for n in "${NAMES[@]}" "${DEX_NAMES[@]}"; do
      where="$PREFIX"
      case "$n" in GOOGLE_CLIENT_ID|GOOGLE_CLIENT_SECRET) where="$DEX_PREFIX" ;; esac
      v="$("${AWS[@]}" ssm get-parameter --name "$where/$n" --with-decryption --query Parameter.Value --output text 2>/dev/null || echo MISSING)"
      case "$v" in
        MISSING) echo "missing      $n" ;;
        PLACEHOLDER) echo "placeholder  $n" ;;
        *) echo "set          $n" ;;
      esac
    done ;;
  *) sed -n '2,12p' "$0"; exit 1 ;;
esac
