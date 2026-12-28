#!/usr/bin/env bash
# Reset the factory graph: drop all of Dgraph's data and schema, then run
# graph-load.sh to put the schema and starting data back.
#
# This deletes everything in the database, including orders and anything else
# written since the last load. Dgraph's users go too, and graph-load.sh makes
# them again, so the page and the hub are refused for a few seconds.
#
# Needs what scripts/graph-login.sh lists. Each cluster's Dgraph has its own
# password, so this can't reset AWS when told kind.
#
# Usage: scripts/graph-reset.sh kind|aws
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# shellcheck source=scripts/graph-login.sh
source "$ROOT/scripts/graph-login.sh"
graph_target "${1:-}"
graph_login

echo "Dropping all data and schema at $DGRAPH_URL"
response="$(graph_curl /alter -H 'Content-Type: application/json' --data-binary '{"drop_all": true}')"
if ! jq -e '.data.code == "Success"' <<<"$response" >/dev/null; then
  echo "Dgraph didn't drop everything:" >&2
  jq . <<<"$response" >&2
  exit 1
fi

DGRAPH_URL="$DGRAPH_URL" "$ROOT/scripts/graph-load.sh" "$1"
