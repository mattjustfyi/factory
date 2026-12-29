#!/usr/bin/env bash
# Connect Restate to the two things it sits between, with the restate command
# inside the Restate pod:
#
#   1. register the hub, so Restate knows which handlers it has
#   2. register Redpanda as a Kafka cluster
#   3. subscribe Equipment/Update to the machine-updates topic
#
# Safe to run again: it registers the hub afresh, and leaves a Kafka cluster or
# subscription that's already there as it is. So changing a setting below means
# deleting the old one first.
#
# Needs Restate, the hub and Redpanda's topic up (scripts/redpanda-topics.sh).
# Uses the current kubectl context; set KUBE_CONTEXT to pin one (for example
# kind-cluster-1, so an open tunnel to AWS is never touched).
set -euo pipefail

SOURCE="kafka://redpanda/machine-updates"
SINK="service://Equipment/Update"

CTX=()
if [ -n "${KUBE_CONTEXT:-}" ]; then CTX=(--context "$KUBE_CONTEXT"); fi
RESTATE=(kubectl ${CTX[@]+"${CTX[@]}"} -n factory exec statefulset/restate -- restate)

# --force replaces the handlers registered at this address. A run in progress
# would carry on with the new code, and fail if its steps had changed, so the
# deploy scripts first check that none is (scripts/check-no-runs.sh). In
# practice each version would have its own address, and the old one would run
# beside the new one until it has no runs left.
"${RESTATE[@]}" deployments register http://hub:9080 --force --yes

if "${RESTATE[@]}" kafka-clusters describe redpanda >/dev/null 2>&1; then
  echo "Kafka cluster redpanda already registered"
else
  "${RESTATE[@]}" kafka-clusters create --yes redpanda bootstrap.servers=redpanda:9092
fi

# Restate would make a second subscription if asked again, and hand every
# update over twice.
existing=$("${RESTATE[@]}" --json subscriptions list --source "$SOURCE" --sink "$SINK")
if grep -qF "$SOURCE" <<<"$existing"; then
  echo "Subscription from $SOURCE to $SINK already exists"
else
  # Read the topic from the start, so nothing sent before now is missed.
  "${RESTATE[@]}" subscriptions create --yes "$SOURCE" "$SINK" \
    group.id=factory-hub auto.offset.reset=earliest
fi

"${RESTATE[@]}" subscriptions list
