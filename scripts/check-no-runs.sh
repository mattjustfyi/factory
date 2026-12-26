#!/usr/bin/env bash
# Fail if a run in Restate has started and not finished. The deploy scripts call
# this before they replace the hub: Restate replays the steps it recorded for a
# run against the new code, and if the steps have changed, the run fails.
#
# A call that's queued or scheduled for later has no steps recorded yet, so it
# doesn't count. A run can still start between this check and the new pod: it
# lowers the risk rather than removing it.
#
# Needs kubectl and jq. Uses the current kubectl context; set KUBE_CONTEXT to
# pin one. SKIP_RUN_CHECK=1 deploys without checking.
set -euo pipefail

if [ "${SKIP_RUN_CHECK:-}" = 1 ]; then
  echo "SKIP_RUN_CHECK=1: not checking for runs in progress."
  exit 0
fi

CTX=()
if [ -n "${KUBE_CONTEXT:-}" ]; then CTX=(--context "$KUBE_CONTEXT"); fi
KUBECTL=(kubectl ${CTX[@]+"${CTX[@]}"} -n factory)

stop() {
  echo "$1" >&2
  echo "Nothing was deployed. To deploy anyway, set SKIP_RUN_CHECK=1." >&2
  exit 1
}

# A new setup has no Restate yet, so nothing can be running.
restate=$("${KUBECTL[@]}" get statefulset restate --ignore-not-found -o name) ||
  stop "Couldn't reach the cluster to check for runs in progress."
if [ -z "$restate" ]; then
  echo "Restate isn't installed, so there are no runs in progress."
  exit 0
fi

# Restate pins a run to the hub version that recorded its first step.
query="SELECT id, target, status FROM sys_invocation
  WHERE pinned_deployment_id IS NOT NULL AND status <> 'completed'
  ORDER BY created_at"
runs=$("${KUBECTL[@]}" exec statefulset/restate -- restate sql --json "$query") ||
  stop "Couldn't ask Restate about runs in progress."
# No runs is "[]". Anything but one list, nothing at all included, stops the
# deploy rather than passing for no runs.
list=$(jq -rs 'if length == 1 and (.[0] | type) == "array" then .[0][] else error("not a list") end
  | "  \(.target)  \(.status)  \(.id)"' <<<"$runs") ||
  stop "Couldn't read Restate's answer about runs in progress."

if [ -n "$list" ]; then
  echo "Runs in progress:" >&2
  echo "$list" >&2
  stop "Runs usually take seconds, so try again shortly. For one that's stuck, see \"Deploying the hub\" in the README."
fi
echo "No runs in progress."
