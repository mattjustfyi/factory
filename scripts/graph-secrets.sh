#!/usr/bin/env bash
# Make the key Dgraph signs its tokens with, and a random password for each of
# its users, and put them in the cluster as the secrets dgraph-acl and
# dgraph-users. Dgraph, the hub and the web app wait to start until these exist.
#
# Safe to run again: a secret that's already there is left alone. It never
# prints a password.
#
# Needs jq, openssl and the factory namespace. For AWS it also needs
# scripts/aws-kubeconfig.sh run once and scripts/aws-tunnel.sh open.
#
# Usage: scripts/graph-secrets.sh kind|aws
set -euo pipefail

case "${1:-}" in
  kind) KUBE=(kubectl --context "kind-${KIND_CLUSTER:-factory}") ;;
  aws) KUBE=(kubectl --kubeconfig "$HOME/.kube/factory-aws.yaml" --context factory-aws) ;;
  *) echo "Usage: $0 kind|aws" >&2; exit 1 ;;
esac

# make_secret NAME KEY...: a secret with a random value for each key.
make_secret() {
  local name="$1" existing key
  shift
  existing="$("${KUBE[@]}" -n factory get secret "$name" --ignore-not-found -o name)"
  if [[ -n "$existing" ]]; then
    echo "$name is already there, left alone"
    return
  fi
  for key in "$@"; do
    printf '%s %s\n' "$key" "$(openssl rand -hex 32)"
  done |
    jq -Rn --arg name "$name" '{
      apiVersion: "v1", kind: "Secret", metadata: {name: $name},
      stringData: ([inputs | split(" ") | {(.[0]): .[1]}] | add)
    }' |
    "${KUBE[@]}" -n factory create -f -
}

make_secret dgraph-acl hmac-secret
make_secret dgraph-users groot hub page-state page-erp page-floor chat-viewer chat-supervisor
