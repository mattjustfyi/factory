#!/usr/bin/env bash
# Deploy from on the server itself. .github/workflows/deploy.yml runs this, as
# root through AWS Systems Manager, from a fresh clone of main. It sets up what
# scripts/aws-deploy.sh expects, runs it, and waits for every rollout.
#
# Needs jq, and /etc/factory/settings.env with FACTORY_DOMAIN and
# LETSENCRYPT_EMAIL (README, "Automatic deploys"). The workflow's log is public,
# so both are blanked out of the output.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
export PATH="$PATH:/usr/local/bin"
export HOME=/var/lib/factory-deploy
export FACTORY_SETTINGS=/etc/factory/settings.env

if [[ ! -f "$FACTORY_SETTINGS" ]]; then
  echo "No $FACTORY_SETTINGS on the server. See the README, \"Automatic deploys\"." >&2
  exit 1
fi
command -v jq >/dev/null || { echo "jq isn't installed on the server." >&2; exit 1; }
# shellcheck source=/dev/null
source "$FACTORY_SETTINGS"
if [[ -z "${FACTORY_DOMAIN:-}" || -z "${LETSENCRYPT_EMAIL:-}" ]]; then
  echo "FACTORY_DOMAIN or LETSENCRYPT_EMAIL is missing from $FACTORY_SETTINGS." >&2
  exit 1
fi
redact() { sed -e "s/${FACTORY_DOMAIN//./\\.}/<domain>/g" -e "s/${LETSENCRYPT_EMAIL//./\\.}/<email>/g"; }

deploy() {
  umask 077
  mkdir -p "$HOME/.kube"
  sed -e 's/: default$/: factory-aws/' /etc/rancher/k3s/k3s.yaml >"$HOME/.kube/factory-aws.yaml"
  local kube=(kubectl --kubeconfig "$HOME/.kube/factory-aws.yaml" --context factory-aws -n factory)

  # An order in progress is usually done in seconds, so wait rather than fail.
  # aws-deploy.sh checks once more.
  for _ in $(seq 10); do
    KUBECONFIG="$HOME/.kube/factory-aws.yaml" KUBE_CONTEXT=factory-aws "$ROOT/scripts/check-no-runs.sh" && break
    sleep 30
  done

  "$ROOT/scripts/aws-deploy.sh"

  local workloads
  workloads=$("${kube[@]}" get deployment,statefulset -o name)
  for workload in $workloads; do
    "${kube[@]}" rollout status "$workload" --timeout=5m
  done
  echo "Deployed $(git -C "$ROOT" rev-parse HEAD)."
}

# One deploy at a time.
exec 9>/run/factory-deploy.lock
flock -w 600 9 || { echo "Another deploy is still running." >&2; exit 1; }

deploy 2>&1 | redact
