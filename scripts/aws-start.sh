#!/usr/bin/env bash
# Start the factory server and wait until it's running.
#
# The Elastic IP and the disk survive a stop, so the subdomain, k3s and the
# placeholder page come back by themselves a minute or two after this ends.
#
# Usage: scripts/aws-start.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/aws-instance.sh
source "$ROOT/scripts/aws-instance.sh"

id="$(factory_instance_id)"
echo "Starting $id..."
aws ec2 start-instances --instance-ids "$id" --output text >/dev/null
aws ec2 wait instance-running --instance-ids "$id"

ip="$(aws ec2 describe-instances --instance-ids "$id" \
  --query 'Reservations[0].Instances[0].PublicIpAddress' --output text)"
echo "Running at $ip. k3s and the page take a minute or two more to come up."
