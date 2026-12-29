#!/usr/bin/env bash
# Build the machine simulator's image on this machine, load it into the kind
# cluster and restart the four simulators so they run the new build.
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
IMAGE="factory-machine-sim:$CLUSTER"
# Pin kubectl to the kind cluster, so an open tunnel to AWS is never touched.
CONTEXT="kind-$CLUSTER"
MACHINES=(mixer-1 oven-1 mixer-2 oven-2)

echo "Building $IMAGE"
docker build -f "$ROOT/build/go-service.Dockerfile" --build-arg PROGRAM=machine-sim -t "$IMAGE" "$ROOT"

kind_load machine-sim

# The tag stays the same, so Kubernetes won't notice a new image by itself.
echo "Restarting the simulators"
for m in "${MACHINES[@]}"; do
  kubectl --context "$CONTEXT" -n factory rollout restart "deployment/$m"
done
for m in "${MACHINES[@]}"; do
  kubectl --context "$CONTEXT" -n factory rollout status "deployment/$m"
done
