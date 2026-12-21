#!/usr/bin/env bash
# Create the machine-updates topic in Redpanda, with rpk inside the pod. Safe
# to run twice: it leaves an existing topic as it is.
#
# One partition and one replica (there's one broker). Retention is capped at
# 256 MiB or 7 days, whichever comes first, so the log can't fill the disk.
#
# Uses the current kubectl context; set KUBE_CONTEXT to pin one (for example
# kind-factory, so an open tunnel to AWS is never touched).
set -euo pipefail

CTX=()
if [ -n "${KUBE_CONTEXT:-}" ]; then CTX=(--context "$KUBE_CONTEXT"); fi
RPK=(kubectl ${CTX[@]+"${CTX[@]}"} -n factory exec statefulset/redpanda -c redpanda -- rpk)

# Topics are only made on purpose, so a typo can't create one. A cluster
# setting, kept in the volume, so it's set here rather than at startup.
"${RPK[@]}" cluster config set auto_create_topics_enabled false

if "${RPK[@]}" topic describe machine-updates >/dev/null 2>&1; then
  echo "Topic machine-updates already exists"
else
  "${RPK[@]}" topic create machine-updates \
    --partitions 1 --replicas 1 \
    --topic-config retention.bytes=268435456 \
    --topic-config retention.ms=604800000
fi
"${RPK[@]}" topic describe machine-updates
