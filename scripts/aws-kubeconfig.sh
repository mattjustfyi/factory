#!/usr/bin/env bash
# Copy k3s's kubeconfig from the factory server into ~/.kube/factory-aws.yaml.
#
# The copy points at https://127.0.0.1:6443, which scripts/aws-tunnel.sh
# forwards to the server, and its context, cluster and user are all named
# factory-aws, so it sits next to the kind cluster without clashing.
#
# Usage: scripts/aws-kubeconfig.sh
# Then:  export KUBECONFIG=~/.kube/config:~/.kube/factory-aws.yaml
set -euo pipefail

# The kubeconfig holds the cluster's admin key.
umask 077

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"

# shellcheck source=/dev/null
source "$SETTINGS"
key="${SSH_PUBLIC_KEY_PATH%.pub}"
key="${key/#\~/$HOME}"
ip="$("$ROOT/scripts/aws-tf.sh" output -raw public_ip)"

out="$HOME/.kube/factory-aws.yaml"
mkdir -p "$HOME/.kube"

# k3s names everything "default". Rename to factory-aws. The server address
# is already https://127.0.0.1:6443.
ssh -i "$key" "ubuntu@$ip" 'sudo cat /etc/rancher/k3s/k3s.yaml' \
  | sed -e 's/: default$/: factory-aws/' > "$out.tmp"
mv "$out.tmp" "$out"

echo "Wrote $out (context factory-aws)."
echo "Add it to kubectl with: export KUBECONFIG=~/.kube/config:$out"
