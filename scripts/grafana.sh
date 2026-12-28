#!/usr/bin/env bash
# Forward Grafana to this machine, on 127.0.0.1 only. This is the only way in:
# Grafana has no login, so it's never on the ingress.
#
#   scripts/grafana.sh kind   http://localhost:3000
#   scripts/grafana.sh aws    http://localhost:13000, so both can be open. Needs
#                             scripts/aws-kubeconfig.sh run once and
#                             scripts/aws-tunnel.sh open
#
# Runs until you press Ctrl-C.
set -euo pipefail

case "${1:-}" in
  kind)
    port=3000
    kube=(kubectl --context "kind-${KIND_CLUSTER:-factory}")
    ;;
  aws)
    port=13000
    config="$HOME/.kube/factory-aws.yaml"
    if [[ ! -f "$config" ]]; then
      echo "No kubeconfig at $config. Run scripts/aws-kubeconfig.sh first." >&2
      exit 1
    fi
    if ! (exec 3<>/dev/tcp/127.0.0.1/6443) 2>/dev/null; then
      echo "Nothing is listening on 127.0.0.1:6443. Open scripts/aws-tunnel.sh first." >&2
      exit 1
    fi
    kube=(kubectl --kubeconfig "$config" --context factory-aws)
    ;;
  *) echo "Usage: $0 kind|aws" >&2; exit 1 ;;
esac

echo "Grafana: http://localhost:$port. Ctrl-C to close."
exec "${kube[@]}" -n factory port-forward --address 127.0.0.1 svc/telemetry "$port:3000"
