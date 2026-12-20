#!/usr/bin/env bash
# Stop the factory server and wait until it's stopped.
#
# A stopped server costs only its disk and Elastic IP. Both are kept, so
# scripts/aws-start.sh brings everything back on the same IP.
#
# Usage: scripts/aws-stop.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/aws-instance.sh
source "$ROOT/scripts/aws-instance.sh"

id="$(factory_instance_id)"
echo "Stopping $id..."
aws ec2 stop-instances --instance-ids "$id" --output text >/dev/null
aws ec2 wait instance-stopped --instance-ids "$id"
echo "Stopped."
