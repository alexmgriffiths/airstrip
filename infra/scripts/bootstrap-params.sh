#!/usr/bin/env bash
# Creates the control plane's SecureString parameters as placeholders so the
# control-plane CDK stack can reference them, then lets an admin fill them.
#
#   ./bootstrap-params.sh create   [--profile p]   # placeholders (idempotent, never overwrites)
#   ./bootstrap-params.sh set NAME [--profile p]   # prompt for a value and store it
#   ./bootstrap-params.sh status   [--profile p]   # which are still placeholders
#
# The GitHub App values can also be written by the control plane's own
# /setup/github flow once it is running.
set -euo pipefail

PLATFORM="${PLATFORM:-runway}"
STAGE="${STAGE:-sandbox}"
PREFIX="/${PLATFORM}/${STAGE}/control-plane"
NAMES=(GITHUB_APP_ID GITHUB_APP_PRIVATE_KEY GITHUB_WEBHOOK_SECRET GOOGLE_CLIENT_ID GOOGLE_CLIENT_SECRET SESSION_SECRET)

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
        "${AWS[@]}" ssm put-parameter --name "$PREFIX/$n" --type SecureString --value "$value" \
          --tags "Key=platform,Value=$PLATFORM" "Key=stage,Value=$STAGE" >/dev/null
        echo "created  $PREFIX/$n"
      fi
    done ;;
  set)
    [[ -n "$target" ]] || { echo "usage: $0 set NAME" >&2; exit 1; }
    if [[ "$target" == GITHUB_APP_PRIVATE_KEY ]]; then
      echo "Paste the PEM, then Ctrl-D:" >&2; value="$(cat)"
    else
      read -rsp "Value for $target: " value; echo >&2
    fi
    "${AWS[@]}" ssm put-parameter --name "$PREFIX/$target" --type SecureString --value "$value" --overwrite >/dev/null
    echo "updated  $PREFIX/$target" ;;
  status)
    for n in "${NAMES[@]}"; do
      v="$("${AWS[@]}" ssm get-parameter --name "$PREFIX/$n" --with-decryption --query Parameter.Value --output text 2>/dev/null || echo MISSING)"
      case "$v" in
        MISSING) echo "missing      $n" ;;
        PLACEHOLDER) echo "placeholder  $n" ;;
        *) echo "set          $n" ;;
      esac
    done ;;
  *) sed -n '2,12p' "$0"; exit 1 ;;
esac
