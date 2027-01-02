#!/usr/bin/env bash
# Make the key Dgraph signs its tokens with, and random passwords for each of its
# users and for the audit trail's database, and put them in the cluster as the
# secrets dgraph-acl, dgraph-users and audit-database. The pods that use them
# wait to start until they exist.
#
# Safe to run again: a password that's already there is left alone, and only
# missing ones are added. It never prints a password.
#
# Needs jq, openssl and the factory namespace. For AWS it also needs
# scripts/aws-kubeconfig.sh run once and scripts/aws-tunnel.sh open.
#
# Usage: scripts/graph-secrets.sh kind|aws
set -euo pipefail

# shellcheck source=scripts/kind-cluster.sh
source "$(dirname "$0")/kind-cluster.sh"

case "${1:-}" in
  kind)
    kind_cluster
    KUBE=(kubectl --context "kind-$CLUSTER")
    ;;
  aws) KUBE=(kubectl --kubeconfig "$HOME/.kube/factory-aws.yaml" --context factory-aws) ;;
  *) echo "Usage: $0 kind|aws" >&2; exit 1 ;;
esac

# make_secret NAME KEY...: a secret with a random value for each key. If it's
# there already, only the keys it doesn't have are added.
make_secret() {
  local name="$1" existing key
  local -a missing=() save
  shift
  existing="$("${KUBE[@]}" -n factory get secret "$name" --ignore-not-found -o json | jq -r '.data // {} | keys[]')"
  for key in "$@"; do
    if ! grep -qxF "$key" <<<"$existing"; then missing+=("$key"); fi
  done
  if [[ ${#missing[@]} == 0 ]]; then
    echo "$name is already there, left alone"
    return
  fi
  if [[ -n "$existing" ]]; then
    save=(patch secret "$name" --patch-file /dev/stdin)
  else
    save=(create -f -)
  fi
  for key in "${missing[@]}"; do
    printf '%s %s\n' "$key" "$(openssl rand -hex 32)"
  done |
    jq -Rn --arg name "$name" '{
      apiVersion: "v1", kind: "Secret", metadata: {name: $name},
      stringData: ([inputs | split(" ") | {(.[0]): .[1]}] | add)
    }' |
    "${KUBE[@]}" -n factory "${save[@]}"
}

make_secret dgraph-acl hmac-secret
make_secret dgraph-users groot hub page-state page-erp page-floor chat-viewer chat-supervisor audit
make_secret audit-database owner audit-service audit-reader
