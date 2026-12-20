#!/usr/bin/env bash
# Deploy the AWS overlay (deploy/k8s/aws) to the factory server.
#
# Loads ~/.config/factory/settings.env (or the file FACTORY_SETTINGS points
# to), replaces the placeholder host factory.example.com with FACTORY_DOMAIN,
# and applies the result with kubectl through the tunnel.
#
# Needs scripts/aws-kubeconfig.sh run once, and scripts/aws-tunnel.sh open.
#
# Usage: scripts/aws-deploy.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"
KUBECONFIG_FILE="$HOME/.kube/factory-aws.yaml"

if [[ ! -f "$SETTINGS" ]]; then
  echo "No settings file at $SETTINGS." >&2
  exit 1
fi
# shellcheck source=/dev/null
source "$SETTINGS"

# The domain goes into a sed expression, so accept only a well-formed
# hostname: dot-separated labels of letters, digits and inner hyphens, each at
# most 63 characters, 253 in all.
label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
if [[ ! "${FACTORY_DOMAIN:-}" =~ ^($label\.)+$label$ ]] || (( ${#FACTORY_DOMAIN} > 253 )); then
  echo "FACTORY_DOMAIN in $SETTINGS is missing or isn't a lower-case hostname." >&2
  exit 1
fi
if [[ "$FACTORY_DOMAIN" == "factory.example.com" ]]; then
  echo "FACTORY_DOMAIN is still the example value. Set your own subdomain in $SETTINGS." >&2
  exit 1
fi

if [[ ! -f "$KUBECONFIG_FILE" ]]; then
  echo "No kubeconfig at $KUBECONFIG_FILE. Run scripts/aws-kubeconfig.sh first." >&2
  exit 1
fi

kubectl kustomize "$ROOT/deploy/k8s/aws" \
  | sed "s/factory\.example\.com/$FACTORY_DOMAIN/g" \
  | kubectl --kubeconfig "$KUBECONFIG_FILE" --context factory-aws apply -f -
