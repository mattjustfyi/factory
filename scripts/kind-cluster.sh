# shellcheck shell=bash
# Shared by the scripts that work on a kind cluster, which source it.
#
# kind_cluster: sets CLUSTER to KIND_CLUSTER or, without it, the cluster this
# Claude session claimed with scripts/cluster.sh. Exits if there's neither,
# rather than guess and change another session's cluster.
#
# kind_ip CLUSTER: prints that cluster's own address on this machine:
# 127.0.0.1 for cluster-1, 127.0.0.2 for cluster-2 and so on. Every cluster
# uses the same ports, each on its own address, so they can all be open at
# once.
#
# kind_host CLUSTER: prints the cluster's name if /etc/hosts has it (see the
# README), or else its address.

kind_cluster() {
  CLUSTER="${KIND_CLUSTER:-}"
  if [[ -z "$CLUSTER" ]]; then
    CLUSTER="$("$(dirname "${BASH_SOURCE[0]}")/cluster.sh" mine)" || exit 1
  fi
  # A mistyped name would get cluster-1's address from kind_ip.
  if [[ ! "$CLUSTER" =~ ^cluster-[0-9]+$ ]]; then
    echo "KIND_CLUSTER is \"$CLUSTER\", but clusters are named cluster-1, cluster-2 and so on." >&2
    exit 1
  fi
}

kind_ip() {
  local n="${1#cluster-}"
  [[ "$n" =~ ^[1-9][0-9]*$ ]] || n=1
  echo "127.0.0.$n"
}

kind_host() {
  local ip
  ip="$(kind_ip "$1")"
  if grep -qE "^${ip}[[:space:]](.*[[:space:]])?$1([[:space:]]|\$)" /etc/hosts; then
    echo "$1"
  else
    echo "$ip"
  fi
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
