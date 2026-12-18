#!/usr/bin/env bash
# Load the factory graph: post the GraphQL schema to Dgraph, wait for it to
# apply, then run the seed mutations in graph/seed/ in name order.
#
# The seed mutations use upsert, so running this again doesn't create
# duplicates; it puts the starting data back to its starting values.
#
# Needs curl and jq, and Dgraph reachable at DGRAPH_URL, e.g. through
#   kubectl -n factory port-forward svc/dgraph 8080:8080
set -euo pipefail

DGRAPH_URL="${DGRAPH_URL:-http://localhost:8080}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCHEMA="$ROOT/graph/schema.graphql"

# post PATH BODY: POST a JSON body and fail on any GraphQL errors.
post() {
  local response
  response="$(curl -sS --fail-with-body -H 'Content-Type: application/json' \
    --data-binary "$2" "$DGRAPH_URL$1")"
  if jq -e 'has("errors")' <<<"$response" >/dev/null; then
    echo "Dgraph returned errors from $1:" >&2
    jq '.errors' <<<"$response" >&2
    exit 1
  fi
  printf '%s' "$response"
}

echo "Posting schema to $DGRAPH_URL/admin/schema"
curl -sS --fail-with-body -H 'Content-Type: application/graphql' \
  --data-binary "@$SCHEMA" "$DGRAPH_URL/admin/schema" | jq -c .

# Dgraph applies the schema in the background. Wait until /admin serves it
# back, then until /graphql answers a query against it.
echo -n "Waiting for the schema to apply"
want="$(cat "$SCHEMA")"
for _ in $(seq 1 30); do
  got="$(post /admin '{"query":"{ getGQLSchema { schema } }"}' |
    jq -r '.data.getGQLSchema.schema // ""')"
  if [[ "$got" == "$want" ]] &&
    curl -sS -H 'Content-Type: application/json' \
      --data-binary '{"query":"{ queryEquipment(first: 1) { id } }"}' \
      "$DGRAPH_URL/graphql" | jq -e 'has("errors") | not' >/dev/null; then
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

for seed in "$ROOT"/graph/seed/*.json; do
  echo "Loading $(basename "$seed")"
  post /graphql "$(cat "$seed")" | jq -c '.data'
done
