#!/usr/bin/env bash
# Forward Dgraph on the factory server to 127.0.0.1:18080 on your Mac, through
# the tunnel. Dgraph has no login and its admin API can drop everything, so it
# is never public: this port-forward is the only way in.
#
# Port 18080, not 8080, so the kind cluster's Dgraph can be forwarded to 8080
# at the same time. Point the graph scripts at AWS with
#   DGRAPH_URL=http://localhost:18080 scripts/graph-load.sh
#
# Needs scripts/aws-kubeconfig.sh run once and scripts/aws-tunnel.sh open.
#
# Usage: scripts/aws-graph-forward.sh   (runs until you press Ctrl-C)
set -euo pipefail

KUBECONFIG_FILE="$HOME/.kube/factory-aws.yaml"
LOCAL_PORT=18080

if [[ ! -f "$KUBECONFIG_FILE" ]]; then
  echo "No kubeconfig at $KUBECONFIG_FILE. Run scripts/aws-kubeconfig.sh first." >&2
  exit 1
fi

# The forward goes through the tunnel's 127.0.0.1:6443. Say so plainly if it
# isn't open, rather than leaving it to kubectl's connection error.
if ! (exec 3<>/dev/tcp/127.0.0.1/6443) 2>/dev/null; then
  echo "Nothing is listening on 127.0.0.1:6443. Open scripts/aws-tunnel.sh first." >&2
  exit 1
fi

echo "Forwarding Dgraph on AWS (context factory-aws) to http://127.0.0.1:$LOCAL_PORT. Ctrl-C to close."
# --address 127.0.0.1: only this Mac can reach it, never the rest of your
# network. Don't change it to 0.0.0.0.
exec kubectl --kubeconfig "$KUBECONFIG_FILE" --context factory-aws -n factory \
  port-forward --address 127.0.0.1 svc/dgraph "$LOCAL_PORT:8080"
