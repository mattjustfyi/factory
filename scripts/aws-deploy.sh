#!/usr/bin/env bash
# Deploy the AWS overlay (deploy/k8s/aws) to the factory server.
#
# Loads ~/.config/factory/settings.env (or the file FACTORY_SETTINGS points
# to), replaces the placeholder host factory.example.com with FACTORY_DOMAIN
# and the placeholder email you@example.com with LETSENCRYPT_EMAIL, and applies
# the result with kubectl through the tunnel.
#
# Needs scripts/aws-kubeconfig.sh run once, scripts/aws-tunnel.sh open, and
# cert-manager installed (see deploy/k8s/aws/cluster-issuer.yaml).
#
# Stops without deploying unless the checkout is the latest main and its pinned
# images match the code (see scripts/check-deploy-current.sh), or if a run in
# Restate is in progress (see scripts/check-no-runs.sh).
#
# Usage: scripts/aws-deploy.sh [--staging]
#   --staging  get the certificate from Let's Encrypt's staging server, which
#              browsers don't trust but which has loose rate limits. Use it to
#              check a new setup, then deploy again without it.
set -euo pipefail

ISSUER=letsencrypt-production
case "${1:-}" in
  "") ;;
  --staging) ISSUER=letsencrypt-staging ;;
  *) echo "Usage: $0 [--staging]" >&2; exit 1 ;;
esac

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
"$ROOT/scripts/check-deploy-current.sh"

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

# The email goes into a sed expression too, so accept only plain addresses.
if [[ ! "${LETSENCRYPT_EMAIL:-}" =~ ^[A-Za-z0-9._%+-]+@($label\.)+$label$ ]]; then
  echo "LETSENCRYPT_EMAIL in $SETTINGS is missing or isn't a plain email address." >&2
  exit 1
fi
if [[ "$LETSENCRYPT_EMAIL" == *@example.com ]]; then
  echo "LETSENCRYPT_EMAIL is still the example value. Set your own address in $SETTINGS." >&2
  exit 1
fi

if [[ ! -f "$KUBECONFIG_FILE" ]]; then
  echo "No kubeconfig at $KUBECONFIG_FILE. Run scripts/aws-kubeconfig.sh first." >&2
  exit 1
fi

kube() { kubectl --kubeconfig "$KUBECONFIG_FILE" --context factory-aws "$@"; }

if ! kube get crd clusterissuers.cert-manager.io >/dev/null 2>&1; then
  echo "cert-manager isn't installed on the server (or the tunnel isn't open)." >&2
  echo "See deploy/k8s/aws/cluster-issuer.yaml for the install command." >&2
  exit 1
fi

KUBECONFIG="$KUBECONFIG_FILE" KUBE_CONTEXT=factory-aws "$ROOT/scripts/check-no-runs.sh"

kubectl kustomize "$ROOT/deploy/k8s/aws" \
  | sed -e "s/factory\.example\.com/$FACTORY_DOMAIN/g" \
        -e "s/you@example\.com/$LETSENCRYPT_EMAIL/g" \
        -e "s/cluster-issuer: letsencrypt-production/cluster-issuer: $ISSUER/" \
  | kube apply -f -
