#!/usr/bin/env bash
# Open an SSH tunnel from 127.0.0.1:6443 on your Mac to the Kubernetes API on
# the factory server. Port 6443 stays closed in the AWS firewall; this is the
# only way in.
#
# Usage: scripts/aws-tunnel.sh   (runs until you press Ctrl-C)
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"
PORT=6443
# How long to wait for the tunnel to come up. ssh gives up on the connection
# itself after ConnectTimeout; the rest is time to log in.
CONNECT_TIMEOUT=10
WAIT_SECONDS=20

# shellcheck source=/dev/null
source "$SETTINGS"
key="${SSH_PUBLIC_KEY_PATH%.pub}"
key="${key/#\~/$HOME}"
ip="$("$ROOT/scripts/aws-tf.sh" output -raw public_ip)"

port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null; }

fail() {
  echo >&2
  echo "Tunnel not open: $1" >&2
  echo "SSH is only allowed from SSH_ALLOWED_CIDR in $SETTINGS. If your IP has" >&2
  echo "changed (a new home IP, or a VPN turned on or off), set it to your current" >&2
  echo "address and run scripts/aws-tf.sh apply, then try again." >&2
  exit 1
}

if port_open; then
  echo "Port $PORT on 127.0.0.1 is already in use. Is another tunnel open?" >&2
  exit 1
fi

# The tunnel below runs against a deadline, so a host key prompt there would
# eat the time and look like a firewall problem. On the first connection to
# this server, ask about the host key here, in the foreground, with no deadline.
if ! ssh-keygen -F "$ip" >/dev/null 2>&1; then
  echo "First connection to $ip: check and accept its host key."
  ssh -i "$key" -o IdentitiesOnly=yes -o ConnectTimeout="$CONNECT_TIMEOUT" \
    "ubuntu@$ip" true || fail "the first ssh to $ip didn't succeed."
fi

# -N: no remote command. ExitOnForwardFailure: fail if 6443 can't be forwarded.
ssh -i "$key" -N -o IdentitiesOnly=yes -o ExitOnForwardFailure=yes \
  -o ConnectTimeout="$CONNECT_TIMEOUT" \
  -L "127.0.0.1:$PORT:127.0.0.1:$PORT" "ubuntu@$ip" &
ssh_pid=$!
# Close the tunnel when this script ends, including on Ctrl-C.
trap 'kill "$ssh_pid" 2>/dev/null || true' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

for ((i = 0; i < WAIT_SECONDS * 2; i++)); do
  if ! kill -0 "$ssh_pid" 2>/dev/null; then
    status=0
    wait "$ssh_pid" || status=$?
    fail "ssh to $ip exited (status $status) before the tunnel came up."
  fi
  # Check ssh is still running too, in case something else took the port.
  if port_open && kill -0 "$ssh_pid" 2>/dev/null; then
    echo "Tunnel open: kubectl --context factory-aws now reaches the server. Ctrl-C to close."
    status=0
    wait "$ssh_pid" || status=$?
    trap - EXIT
    echo "Tunnel closed (ssh exited with status $status)." >&2
    exit "$status"
  fi
  sleep 0.5
done

fail "ssh to $ip didn't connect within $WAIT_SECONDS seconds."
