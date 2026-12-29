#!/usr/bin/env bash
# Set up who can do what in the factory graph: Dgraph's groups, and a user for
# each part of the factory, with the passwords scripts/graph-secrets.sh made.
#
# scripts/graph-load.sh runs this too. Run it by itself to add the users to a
# graph that's already loaded, without putting its stock back to the start.
# Safe to run again.
#
# Needs the schema loaded, and what scripts/graph-login.sh lists.
#
# Usage: scripts/graph-users.sh kind|aws
set -euo pipefail

# shellcheck source=scripts/graph-login.sh
source "$(cd "$(dirname "$0")" && pwd)/graph-login.sh"
graph_target "${1:-}"
graph_login

# Every field in the factory's schema, from Dgraph, so a new one is covered by
# running this again. Dgraph's own fields start with "dgraph.".
FIELDS="$(graph_curl /query -H 'Content-Type: application/dql' --data-binary 'schema {}' |
  jq -c '[.data.schema[].predicate | select(startswith("dgraph.") | not)]')"
if [[ "$(jq length <<<"$FIELDS")" == 0 ]]; then
  echo "The graph has no schema yet. Run scripts/graph-load.sh $1 instead." >&2
  exit 1
fi

# The groups. A permission is 4 to read, 2 to write or 6 for both, and a user
# in two groups gets both. Everyone needs dgraph.type, which says what type a
# thing is: without it Dgraph can't tell that a lot's material exists. Adding a
# lot also writes the link back from its material. materialActuals is left out,
# as it's the record of which job made or used a lot.
#
# Users and groups can't share a name.
GROUPS_JSON="$(jq -c '
  def rules($permission): map({predicate: ., permission: $permission});
  {
    "read-factory": (. + ["dgraph.type"] | rules(4)),
    "write-factory": (. + ["dgraph.type"] | rules(6)),
    "write-stock": (map(select(startswith("MaterialLot.") and . != "MaterialLot.materialActuals"))
      + ["MaterialDefinition.lots", "dgraph.type"] | rules(2))
  }' <<<"$FIELDS")"

USERS_JSON='{
  "hub": ["write-factory"],
  "page-state": ["read-factory"],
  "page-erp": ["read-factory"],
  "page-floor": ["read-factory"],
  "audit": ["read-factory"],
  "chat-viewer": ["read-factory"],
  "chat-supervisor": ["read-factory", "write-stock"]
}'

existing="$(jq -n '{query: "{ queryGroup { name } queryUser { name } }"}' | graph_post /admin)"

for group in $(jq -r 'keys[]' <<<"$GROUPS_JSON"); do
  if ! jq -e --arg name "$group" 'any(.data.queryGroup[]; .name == $name)' <<<"$existing" >/dev/null; then
    jq -n --arg name "$group" '{
        query: "mutation ($name: String!) { addGroup(input: [{name: $name}]) { group { name } } }",
        variables: {name: $name}
      }' | graph_post /admin >/dev/null
  fi
  jq --arg name "$group" '{
      query: "mutation ($name: String!, $rules: [RuleRef!]!) { updateGroup(input: {filter: {name: {eq: $name}}, set: {rules: $rules}}) { group { name } } }",
      variables: {name: $name, rules: .[$name]}
    }' <<<"$GROUPS_JSON" | graph_post /admin >/dev/null
  echo "Group $group"
done

for user in $(jq -r 'keys[]' <<<"$USERS_JSON"); do
  if jq -e --arg name "$user" 'any(.data.queryUser[]; .name == $name)' <<<"$existing" >/dev/null; then
    mutation='mutation ($name: String!, $password: String!, $groups: [GroupRef]) { updateUser(input: {filter: {name: {eq: $name}}, set: {password: $password, groups: $groups}}) { user { name } } }'
  else
    mutation='mutation ($name: String!, $password: String!, $groups: [GroupRef]) { addUser(input: [{name: $name, password: $password, groups: $groups}]) { user { name } } }'
  fi
  jq --arg name "$user" --arg mutation "$mutation" --argjson users "$USERS_JSON" '{
      query: $mutation,
      variables: {name: $name, password: .[$name], groups: ($users[$name] | map({name: .}))}
    }' <<<"$PASSWORDS" | graph_post /admin >/dev/null
  echo "User $user"
done
