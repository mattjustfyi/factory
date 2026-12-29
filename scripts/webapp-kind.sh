#!/usr/bin/env bash
# Build the web app's image on this machine, load it into the kind cluster and
# restart the web app so it runs the new build.
#
# Uses this session's cluster from scripts/cluster.sh, or the one KIND_CLUSTER
# names.
#
# Needs Docker, kind and kubectl.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/kind-cluster.sh
source "$ROOT/scripts/kind-cluster.sh"
kind_cluster
IMAGE="factory-webapp:$CLUSTER"
# Pin kubectl to the kind cluster, so an open tunnel to AWS is never touched.
CONTEXT="kind-$CLUSTER"

echo "Building $IMAGE"
docker build -f "$ROOT/build/go-service.Dockerfile" --build-arg PROGRAM=webapp -t "$IMAGE" "$ROOT"

kind_load webapp

# The tag stays the same, so Kubernetes won't notice a new image by itself.
echo "Restarting the web app"
kubectl --context "$CONTEXT" -n factory rollout restart deployment/webapp
kubectl --context "$CONTEXT" -n factory rollout status deployment/webapp
