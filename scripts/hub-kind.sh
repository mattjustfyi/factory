#!/usr/bin/env bash
# Build the hub's image on this machine, load it into the kind cluster and
# restart the hub so it runs the new build.
#
# The image is tagged factory-hub:local, the tag deploy/k8s/local expects.
# Run `kubectl apply -k deploy/k8s/local` once first so the Deployment exists.
# After adding or renaming a handler, run scripts/restate-setup.sh too, so
# Restate learns about it.
#
# Needs Docker, kind and kubectl, with the kind cluster from
# deploy/kind/cluster.yaml running.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="factory-hub:local"
CLUSTER="${KIND_CLUSTER:-factory}"
# Pin kubectl to the kind cluster, so an open tunnel to AWS is never touched.
CONTEXT="kind-$CLUSTER"

echo "Building $IMAGE"
docker build -f "$ROOT/build/go-service.Dockerfile" --build-arg PROGRAM=hub -t "$IMAGE" "$ROOT"

echo "Loading $IMAGE into kind cluster $CLUSTER"
kind load docker-image "$IMAGE" --name "$CLUSTER"

# The tag stays the same, so Kubernetes won't notice a new image by itself.
echo "Restarting the hub"
kubectl --context "$CONTEXT" -n factory rollout restart deployment/hub
kubectl --context "$CONTEXT" -n factory rollout status deployment/hub
