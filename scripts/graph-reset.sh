#!/usr/bin/env bash
# Reset the factory graph: drop all of Dgraph's data and schema, then run
# graph-load.sh to put the schema and starting data back.
#
# This deletes everything in the database, including orders and anything else
# written since the last load.
#
# Needs curl and jq, and Dgraph reachable at DGRAPH_URL, e.g. through
#   kubectl -n factory port-forward svc/dgraph 8080:8080
set -euo pipefail

DGRAPH_URL="${DGRAPH_URL:-http://localhost:8080}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

echo "Dropping all data and schema at $DGRAPH_URL"
response="$(curl -sS --fail-with-body -H 'Content-Type: application/json' \
  --data-binary '{"drop_all": true}' "$DGRAPH_URL/alter")"
if ! jq -e '.data.code == "Success"' <<<"$response" >/dev/null; then
  echo "Dgraph didn't drop everything:" >&2
  jq . <<<"$response" >&2
  exit 1
fi

"$ROOT/scripts/graph-load.sh"
