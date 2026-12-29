#!/usr/bin/env bash
# Install or upgrade Restate from its Helm chart, with the settings in
# deploy/restate/values.yaml. Safe to run twice.
#
# Apply the overlay first (kubectl apply -k deploy/k8s/local, or
# scripts/aws-deploy.sh): it makes the namespace, Restate's service account and
# its network policy.
#
# Before raising CHART_VERSION, read Restate's release notes: the stage 4 plan
# relies on its built-in Kafka subscription, which a later version will drop.
# Change the image's tag and digest in the values file with it.
#
# Needs Helm and kubectl. Uses the current kubectl context; set KUBE_CONTEXT to
# pin one (for example kind-cluster-1, so an open tunnel to AWS is never
# touched).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CHART="oci://ghcr.io/restatedev/restate-helm"
CHART_VERSION="1.8.2"

HELM_CTX=()
CTX=()
if [ -n "${KUBE_CONTEXT:-}" ]; then
  HELM_CTX=(--kube-context "$KUBE_CONTEXT")
  CTX=(--context "$KUBE_CONTEXT")
fi

helm upgrade --install restate "$CHART" --version "$CHART_VERSION" \
  --namespace factory ${HELM_CTX[@]+"${HELM_CTX[@]}"} \
  --values "$ROOT/deploy/restate/values.yaml"

kubectl ${CTX[@]+"${CTX[@]}"} -n factory rollout status statefulset/restate --timeout=5m
