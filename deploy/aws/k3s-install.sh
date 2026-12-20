#!/usr/bin/env bash
# Install k3s on the factory server, pinned to one version.
#
# Runs on the server, not on your Mac. From the repo folder on the Mac:
#   ssh -i ~/.ssh/factory_ed25519 ubuntu@<server IP> 'bash -s' < deploy/aws/k3s-install.sh
#
# Running it again with the same version changes nothing; with a new version it
# upgrades k3s in place.
set -euo pipefail

K3S_VERSION="v1.37.4+k3s1"

# The installer from the same release as the binary, rather than whatever
# get.k3s.io serves today. It checks the binary's sha256 before installing.
INSTALLER_URL="https://raw.githubusercontent.com/k3s-io/k3s/${K3S_VERSION/+/%2B}/install.sh"

installer="$(mktemp)"
trap 'rm -f "$installer"' EXIT
curl -sfL "$INSTALLER_URL" -o "$installer"

# Graceful node shutdown. k3s's service doesn't stop its pods when it stops,
# so on a server stop the OS signals the containers directly and kills any
# that are slow (Dgraph Zero was killed mid-shutdown). With these settings the
# kubelet holds a systemd delay lock and stops pods the Kubernetes way first:
# regular pods in the first 25 seconds, then system pods in the last 5. Off
# (0s) unless set. 30 seconds in all, because Ubuntu's unattended-upgrades
# caps logind's InhibitDelayMaxSec at 30; a longer grace period would need
# that capped file masked. Keep every pod's terminationGracePeriodSeconds well
# under 25.
K3S_CONFIG=/etc/rancher/k3s/config.yaml
config="$(cat <<'EOF'
kubelet-arg:
  - "shutdown-grace-period=30s"
  - "shutdown-grace-period-critical-pods=5s"
EOF
)"
config_changed=false
if [[ "$(sudo cat "$K3S_CONFIG" 2>/dev/null)" != "$config" ]]; then
  sudo install -d -m 0755 "$(dirname "$K3S_CONFIG")"
  printf '%s\n' "$config" | sudo tee "$K3S_CONFIG" >/dev/null
  config_changed=true
fi

# Traefik (ingress), local-path storage, CoreDNS and metrics-server stay on,
# as k3s ships them. The kubeconfig stays readable by root only; fetch it with
# scripts/aws-kubeconfig.sh.
sudo env INSTALL_K3S_VERSION="$K3S_VERSION" sh "$installer" server

# The installer only restarts k3s when the version or its service file
# changes, not when config.yaml does. Restarting k3s leaves the pods running.
if [[ "$config_changed" == true ]]; then
  echo "k3s config changed; restarting k3s..."
  sudo systemctl restart k3s
fi

echo "Waiting for the node to be ready..."
# The node takes a few seconds to register after k3s starts, and kubectl wait
# fails straight away if there's nothing to wait for yet.
for _ in $(seq 60); do
  if sudo k3s kubectl get nodes -o name 2>/dev/null | grep -q .; then
    break
  fi
  sleep 2
done
sudo k3s kubectl wait --for=condition=Ready node --all --timeout=120s
sudo k3s kubectl get nodes -o wide
