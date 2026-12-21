#!/usr/bin/env bash
# Build the machine simulator's image on this machine, load it into the kind
# cluster and restart the four simulators so they run the new build.
#
# The image is tagged factory-machine-sim:local, the tag deploy/k8s/local
# expects. Run `kubectl apply -k deploy/k8s/local` once first so the
# Deployments exist.
#
# Needs Docker, kind and kubectl, with the kind cluster from
# deploy/kind/cluster.yaml running.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="factory-machine-sim:local"
CLUSTER="${KIND_CLUSTER:-factory}"
# Pin kubectl to the kind cluster, so an open tunnel to AWS is never touched.
CONTEXT="kind-$CLUSTER"
MACHINES=(mixer-1 oven-1 mixer-2 oven-2)

echo "Building $IMAGE"
docker build -f "$ROOT/build/go-service.Dockerfile" --build-arg PROGRAM=machine-sim -t "$IMAGE" "$ROOT"

echo "Loading $IMAGE into kind cluster $CLUSTER"
kind load docker-image "$IMAGE" --name "$CLUSTER"

# The tag stays the same, so Kubernetes won't notice a new image by itself.
echo "Restarting the simulators"
for m in "${MACHINES[@]}"; do
  kubectl --context "$CONTEXT" -n factory rollout restart "deployment/$m"
done
for m in "${MACHINES[@]}"; do
  kubectl --context "$CONTEXT" -n factory rollout status "deployment/$m"
done
