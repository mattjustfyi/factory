#!/usr/bin/env bash
# Run Terraform for the factory server with your settings.
#
# Loads ~/.config/factory/settings.env (or the file FACTORY_SETTINGS points
# to), passes the values to Terraform as TF_VAR_… variables, and keeps the
# state and Terraform's working folder in ~/.config/factory/, outside the repo.
#
# Usage: scripts/aws-tf.sh init|plan|apply|output|destroy [terraform args...]
set -euo pipefail

# The state and Terraform's working folder record the server's IP and the
# account ID, so keep everything this script creates readable only by you.
umask 077

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"
CONFIG_DIR="$(dirname "$SETTINGS")"

if [[ ! -f "$SETTINGS" ]]; then
  echo "No settings file at $SETTINGS." >&2
  echo "Copy deploy/aws/settings.env.example there and fill it in." >&2
  exit 1
fi

# The settings file is run as shell code, so only point this at a file you
# wrote yourself.
set -a
# shellcheck source=/dev/null
source "$SETTINGS"
set +a

for name in AWS_PROFILE AWS_REGION SSH_ALLOWED_CIDR SSH_PUBLIC_KEY_PATH; do
  if [[ -z "${!name:-}" ]]; then
    echo "$name is not set in $SETTINGS." >&2
    exit 1
  fi
done

key_path="${SSH_PUBLIC_KEY_PATH/#\~/$HOME}"
if [[ ! -f "$key_path" ]]; then
  echo "No SSH public key at $key_path (SSH_PUBLIC_KEY_PATH)." >&2
  exit 1
fi

export AWS_PROFILE
export TF_VAR_region="$AWS_REGION"
export TF_VAR_ssh_allowed_cidr="$SSH_ALLOWED_CIDR"
TF_VAR_ssh_public_key="$(<"$key_path")"
export TF_VAR_ssh_public_key
# The private key sits next to the public one, without the .pub.
export TF_VAR_ssh_private_key_path="${SSH_PUBLIC_KEY_PATH%.pub}"

# Terraform's working folder (the downloaded provider) lives outside the repo
# too, so every checkout and worktree shares it.
export TF_DATA_DIR="$CONFIG_DIR/terraform"
mkdir -p "$TF_DATA_DIR"

cmd="${1:-plan}"
shift || true

if [[ "$cmd" == "init" ]]; then
  exec terraform -chdir="$ROOT/deploy/aws" init \
    -backend-config="path=$CONFIG_DIR/terraform.tfstate" "$@"
fi

exec terraform -chdir="$ROOT/deploy/aws" "$cmd" "$@"
