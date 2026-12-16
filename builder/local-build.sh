#!/usr/bin/env bash
# Mirror the CodeBuild "build" phase locally so a build plan can be checked
# before it runs in AWS. No ECR, no Trivy, no token: just source → image.
#
# Usage: ./local-build.sh <path-to-repo> <dockerfile|buildpacks|static> [BP_KEY=VALUE ...]
#   e.g. ./local-build.sh ~/code/my-vite-app static BP_WEB_SERVER_ROOT=dist
set -euo pipefail

CONTEXT="${1:?path to repo}"
BUILDER="${2:?dockerfile|buildpacks|static}"
shift 2

IMAGE_TAG="${PLATFORM:-airstrip}-local/$(basename "$CONTEXT"):dev"
PAKETO_BUILDER="${PAKETO_BUILDER:-paketobuildpacks/builder-jammy-base:latest}"

case "$BUILDER" in
  dockerfile)
    docker build -t "$IMAGE_TAG" "$CONTEXT"
    ;;
  buildpacks|static)
    command -v pack >/dev/null || { echo "install pack: brew install buildpacks/tap/pack" >&2; exit 1; }
    ENV_ARGS=(--env PORT=8080)
    for kv in "$@"; do ENV_ARGS+=(--env "$kv"); done
    if [[ "$BUILDER" == static ]]; then
      ENV_ARGS+=(--env BP_NODE_RUN_SCRIPTS=build --env BP_WEB_SERVER=nginx --env BP_WEB_SERVER_ENABLE_PUSH_STATE=true)
    fi
    pack build "$IMAGE_TAG" --path "$CONTEXT" --builder "$PAKETO_BUILDER" --trust-builder "${ENV_ARGS[@]}"
    ;;
  *)
    echo "unknown builder: $BUILDER" >&2; exit 2
    ;;
esac

echo
echo "built $IMAGE_TAG — run it with:"
echo "  docker run --rm -p 8080:8080 $IMAGE_TAG"
