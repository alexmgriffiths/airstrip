#!/usr/bin/env bash
# Build, push and roll the control plane by hand (what the deploy workflow's
# image + roll jobs do). Usage: AWS_PROFILE=<your profile> ./roll-control-plane.sh [tag]
set -euo pipefail
cd "$(dirname "$0")/../.."

PLATFORM="${PLATFORM:-airstrip}"; STAGE="${STAGE:-sandbox}"
export AWS_REGION="${AWS_REGION:-us-east-1}"
TAG="${1:-manual-$(date -u +%Y%m%d%H%M%S)}"

ACCOUNT="$(aws sts get-caller-identity --query Account --output text)"
REGISTRY="${ACCOUNT}.dkr.ecr.${AWS_REGION}.amazonaws.com"
REPO="${REGISTRY}/${PLATFORM}/control-plane"
CLUSTER="${PLATFORM}-${STAGE}"
SERVICE="${PLATFORM}-control-plane"

echo "building ${REPO}:${TAG}"
docker build --platform linux/amd64 -t "${REPO}:${TAG}" -t "${REPO}:latest" .
aws ecr get-login-password | docker login --username AWS --password-stdin "$REGISTRY" >/dev/null
docker push "${REPO}:${TAG}"
docker push "${REPO}:latest"

echo "rolling ${SERVICE} on ${CLUSTER}"
TD="$(aws ecs describe-services --cluster "$CLUSTER" --services "$SERVICE" --query 'services[0].taskDefinition' --output text)"
aws ecs describe-task-definition --task-definition "$TD" --query taskDefinition \
  | jq --arg img "${REPO}:${TAG}" --arg tag "${TAG}" '.containerDefinitions[0].image = $img
      | .containerDefinitions[0].healthCheck.command = ["CMD","/app/api","-healthcheck"]
      | .containerDefinitions[0].environment = ([.containerDefinitions[0].environment[]? | select(.name != "IMAGE_TAG")] + [{"name":"IMAGE_TAG","value":$tag}])
      | del(.taskDefinitionArn,.revision,.status,.requiresAttributes,.compatibilities,.registeredAt,.registeredBy)' \
  > /tmp/${PLATFORM}-td.json
NEW="$(aws ecs register-task-definition --cli-input-json file:///tmp/${PLATFORM}-td.json --query 'taskDefinition.taskDefinitionArn' --output text)"
aws ecs update-service --cluster "$CLUSTER" --service "$SERVICE" --task-definition "$NEW" >/dev/null
aws ecs wait services-stable --cluster "$CLUSTER" --services "$SERVICE"
echo "live: ${REPO}:${TAG} (${NEW##*/})"
