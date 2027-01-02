#!/usr/bin/env bash
# Add the chatbot's view of the audit trail, and its database user, to a
# PostgreSQL that's already there, or bring them up to date. A new database gets
# them by itself. Safe to run again, and it changes no records.
#
# Run it after scripts/graph-secrets.sh, and after the deploy that gives
# PostgreSQL the user's password. For AWS it needs scripts/aws-kubeconfig.sh run
# once and scripts/aws-tunnel.sh open.
#
# Usage: scripts/audit-views.sh kind|aws
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/kind-cluster.sh
source "$ROOT/scripts/kind-cluster.sh"

case "${1:-}" in
  kind)
    kind_cluster
    KUBE=(kubectl --context "kind-$CLUSTER")
    ;;
  aws) KUBE=(kubectl --kubeconfig "$HOME/.kube/factory-aws.yaml" --context factory-aws) ;;
  *) echo "Usage: $0 kind|aws" >&2; exit 1 ;;
esac
IN_POSTGRES=("${KUBE[@]}" -n factory exec -i postgres-0 -c postgres --)

"${IN_POSTGRES[@]}" sh -c 'psql -q --set=ON_ERROR_STOP=1 --single-transaction -U "$POSTGRES_USER" -d "$POSTGRES_DB"' \
  <"$ROOT/deploy/k8s/base/audit/views.sql"
"${IN_POSTGRES[@]}" bash -e <"$ROOT/deploy/k8s/base/audit/set-password.sh"
echo "The chatbot's view of the audit trail is up to date"
