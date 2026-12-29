# shellcheck shell=bash
# Shared by the scripts that work on a kind cluster, which source it.
#
# kind_cluster: sets CLUSTER to KIND_CLUSTER or, without it, the cluster this
# Claude session claimed with scripts/cluster.sh. Exits if there's neither,
# rather than guess and change another session's cluster.
#
# kind_port BASE CLUSTER: prints that cluster's port on this machine for
# something that's on BASE for cluster-1. Each cluster's ports are 10 higher
# than the last one's, so they can all be open at once.

kind_cluster() {
  CLUSTER="${KIND_CLUSTER:-}"
  if [[ -z "$CLUSTER" ]]; then
    CLUSTER="$("$(dirname "${BASH_SOURCE[0]}")/cluster.sh" mine)" || exit 1
  fi
}

kind_port() {
  local n="${2#cluster-}"
  [[ "$n" =~ ^[1-9][0-9]*$ ]] || n=1
  echo $(($1 + (n - 1) * 10))
}

# kind_load PROGRAM: loads factory-PROGRAM:CLUSTER into the cluster as
# factory-PROGRAM:local, the tag deploy/k8s/local expects. The tag on this
# machine has the cluster's name, so sessions building at the same time can't
# load each other's code.
kind_load() {
  local image="factory-$1"
  echo "Loading $image into kind cluster $CLUSTER"
  kind load docker-image "$image:$CLUSTER" --name "$CLUSTER"
  docker exec "$CLUSTER-control-plane" ctr -n k8s.io images tag --force \
    "docker.io/library/$image:$CLUSTER" "docker.io/library/$image:local" >/dev/null
}
