# Shared by aws-start.sh and aws-stop.sh: loads the settings and finds the
# factory server by its tags. Sourced, not run.

SETTINGS="${FACTORY_SETTINGS:-$HOME/.config/factory/settings.env}"

if [[ ! -f "$SETTINGS" ]]; then
  echo "No settings file at $SETTINGS." >&2
  echo "Copy deploy/aws/settings.env.example there and fill it in." >&2
  exit 1
fi

# shellcheck source=/dev/null
source "$SETTINGS"
export AWS_PROFILE
export AWS_REGION

# Prints the instance ID of the server Terraform made (tagged Name=factory and
# Project=factory). Fails unless there's exactly one, terminated ones aside.
factory_instance_id() {
  local ids
  ids="$(aws ec2 describe-instances \
    --filters Name=tag:Name,Values=factory Name=tag:Project,Values=factory \
      Name=instance-state-name,Values=pending,running,stopping,stopped \
    --query 'Reservations[].Instances[].InstanceId' --output text)" || exit 1
  local count
  count="$(( $(wc -w <<<"$ids") ))"
  if [[ "$count" -ne 1 ]]; then
    echo "Expected one factory server, found $count: ${ids:-none}." >&2
    exit 1
  fi
  echo "$ids"
}
