#!/usr/bin/env bash
# Put the chatbot's Claude API key in the cluster, as the secret
# claude-api-key, and restart the web app so it picks the key up.
#
# Reads CLAUDE_CHATBOT_KEY from ~/.config/factory/settings.env (or the file
# FACTORY_SETTINGS points to). Run it again after changing the key.
#
# Needs the factory namespace, so deploy first. For AWS it also needs
# scripts/aws-kubeconfig.sh run once and scripts/aws-tunnel.sh open.
#
# Usage: scripts/chat-key.sh kind|aws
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

SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"
if [[ ! -f "$SETTINGS" ]]; then
  echo "No settings file at $SETTINGS." >&2
  exit 1
fi
# shellcheck source=/dev/null
source "$SETTINGS"

if [[ -z "${CLAUDE_CHATBOT_KEY:-}" || "$CLAUDE_CHATBOT_KEY" == "your-api-key" ]]; then
  echo "CLAUDE_CHATBOT_KEY in $SETTINGS is missing or still the example value." >&2
  exit 1
fi

# The key goes in on standard input, not as an argument, where other programs
# on this machine could see it.
printf '%s' "$CLAUDE_CHATBOT_KEY" \
  | "${KUBE[@]}" -n factory create secret generic claude-api-key --from-file=key=/dev/stdin --dry-run=client -o yaml \
  | "${KUBE[@]}" -n factory apply -f -

"${KUBE[@]}" -n factory rollout restart deployment/webapp
"${KUBE[@]}" -n factory rollout status deployment/webapp
