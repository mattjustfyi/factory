#!/usr/bin/env bash
# Load the factory graph: post the GraphQL schema to Dgraph, wait for it to
# apply, set up Dgraph's users (scripts/graph-users.sh), then run the seed
# mutations in graph/seed/ in name order.
#
# The seed mutations use upsert, so running this again doesn't create
# duplicates; it puts the starting data back to its starting values.
#
# Needs scripts/graph-secrets.sh run once, and what scripts/graph-login.sh
# lists.
#
# Usage: scripts/graph-load.sh kind|aws
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCHEMA="$ROOT/graph/schema.graphql"

# shellcheck source=scripts/graph-login.sh
source "$ROOT/scripts/graph-login.sh"
graph_target "${1:-}"
graph_login

echo "Posting schema to $DGRAPH_URL/admin/schema"
graph_curl /admin/schema -H 'Content-Type: application/graphql' --data-binary "@$SCHEMA" | jq -c .

# Dgraph applies the schema in the background. Wait until /admin serves it
# back, then until /graphql answers a query against it.
echo -n "Waiting for the schema to apply"
want="$(cat "$SCHEMA")"
for _ in $(seq 1 30); do
  got="$(graph_post /admin <<<'{"query":"{ getGQLSchema { schema } }"}' |
    jq -r '.data.getGQLSchema.schema // ""')"
  if [[ "$got" == "$want" ]] &&
    graph_curl /graphql -H 'Content-Type: application/json' \
      --data-binary '{"query":"{ queryEquipment(first: 1) { id } }"}' | jq -e 'has("errors") | not' >/dev/null; then
    echo " done"
    break
  fi
  echo -n "."
  sleep 1
done
if [[ "$got" != "$want" ]]; then
  echo " gave up after 30s" >&2
  exit 1
fi

# Before the starting data, so the page can read it as soon as it's there.
DGRAPH_URL="$DGRAPH_URL" "$ROOT/scripts/graph-users.sh" "$1"

for seed in "$ROOT"/graph/seed/*.json; do
  echo "Loading $(basename "$seed")"
  graph_post /graphql <"$seed" | jq -c '.data'
done
