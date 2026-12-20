#!/usr/bin/env bash
# Open an SSH tunnel from 127.0.0.1:6443 on your Mac to the Kubernetes API on
# the factory server. Port 6443 stays closed in the AWS firewall; this is the
# only way in.
#
# Usage: scripts/aws-tunnel.sh   (runs until you press Ctrl-C)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"

# shellcheck source=/dev/null
source "$SETTINGS"
key="${SSH_PUBLIC_KEY_PATH%.pub}"
key="${key/#\~/$HOME}"
ip="$("$ROOT/scripts/aws-tf.sh" output -raw public_ip)"

echo "Tunnel open: kubectl --context factory-aws now reaches the server. Ctrl-C to close."
# -N: no remote command. ExitOnForwardFailure: fail if 6443 is already taken.
exec ssh -i "$key" -N -o IdentitiesOnly=yes -o ExitOnForwardFailure=yes \
  -L 127.0.0.1:6443:127.0.0.1:6443 "ubuntu@$ip"
