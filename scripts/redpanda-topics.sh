#!/usr/bin/env bash
# Create the topics in Redpanda, with rpk inside the pod: machine-updates, from
# the machines, and dgraph-cdc, which has every change to the graph for the audit
# trail. Safe to run twice: it leaves an existing topic as it is.
#
# One partition, which keeps the messages in order, and one replica (there's one
# broker). Retention is capped at 256 MiB or 7 days, whichever comes first, so
# the log can't fill the disk.
#
# Uses the current kubectl context; set KUBE_CONTEXT to pin one (for example
# kind-cluster-1, so an open tunnel to AWS is never touched).
set -euo pipefail

CTX=()
if [ -n "${KUBE_CONTEXT:-}" ]; then CTX=(--context "$KUBE_CONTEXT"); fi
RPK=(kubectl ${CTX[@]+"${CTX[@]}"} -n factory exec statefulset/redpanda -c redpanda -- rpk)

# Topics are only made on purpose, so a typo can't create one. A cluster
# setting, kept in the volume, so it's set here rather than at startup.
"${RPK[@]}" cluster config set auto_create_topics_enabled false

for topic in machine-updates dgraph-cdc; do
  if "${RPK[@]}" topic describe "$topic" >/dev/null 2>&1; then
    echo "Topic $topic already exists"
  else
    "${RPK[@]}" topic create "$topic" \
      --partitions 1 --replicas 1 \
      --topic-config retention.bytes=268435456 \
      --topic-config retention.ms=604800000
  fi
  "${RPK[@]}" topic describe "$topic"
done
