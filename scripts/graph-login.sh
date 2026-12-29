# shellcheck shell=bash
# Shared by the graph scripts, which source it. It picks the cluster, signs in
# to its Dgraph as groot, Dgraph's built-in admin, and sends requests.
#
# Needs curl, jq and kubectl, and Dgraph forwarded: to localhost:8080 for
# cluster-1 (8090 for cluster-2 and so on)
#   kubectl --context kind-cluster-1 -n factory port-forward svc/dgraph 8080:8080
# and to localhost:18080 for AWS (scripts/aws-graph-forward.sh). Set DGRAPH_URL
# for any other address.
#
# Passwords and tokens go to other programs on standard input, through a pipe
# or in the environment, never as arguments, where other users could see them.

# shellcheck source=scripts/kind-cluster.sh
source "$(dirname "${BASH_SOURCE[0]}")/kind-cluster.sh"

# Dgraph's own password for groot, on a new database or after a reset.
DEFAULT_GROOT_PASSWORD=password

# graph_target kind|aws: sets KUBE, DGRAPH_URL and PASSWORDS (every Dgraph
# user's password, as JSON).
graph_target() {
  case "${1:-}" in
    kind)
      kind_cluster
      KUBE=(kubectl --context "kind-$CLUSTER")
      DGRAPH_URL="${DGRAPH_URL:-http://localhost:$(kind_port 8080 "$CLUSTER")}"
      ;;
    aws)
      KUBE=(kubectl --kubeconfig "$HOME/.kube/factory-aws.yaml" --context factory-aws)
      DGRAPH_URL="${DGRAPH_URL:-http://localhost:18080}"
      ;;
    *) echo "Usage: $0 kind|aws" >&2; exit 1 ;;
  esac
  if ! PASSWORDS="$("${KUBE[@]}" -n factory get secret dgraph-users -o json | jq -c '.data | map_values(@base64d)')"; then
    echo "Couldn't read Dgraph's passwords. Run scripts/graph-secrets.sh $1 first." >&2
    exit 1
  fi
}

# groot_token PASSWORD: prints a token, or nothing if Dgraph refuses.
groot_token() {
  PASSWORD="$1" jq -n '{
      query: "mutation ($password: String!) { login(userId: \"groot\", password: $password) { response { accessJWT } } }",
      variables: {password: env.PASSWORD}
    }' |
    curl -sS -H 'Content-Type: application/json' --data-binary @- "$DGRAPH_URL/admin" |
    jq -r '.data.login.response.accessJWT // ""'
}

# graph_login: signs in as groot and sets TOKEN. If groot still has Dgraph's
# default password, it's changed to ours first.
graph_login() {
  local password
  password="$(jq -r .groot <<<"$PASSWORDS")"
  # Dgraph makes groot a moment after it starts, or after a reset.
  for _ in $(seq 1 15); do
    TOKEN="$(groot_token "$password" || true)"
    if [[ -n "$TOKEN" ]]; then return; fi
    TOKEN="$(groot_token "$DEFAULT_GROOT_PASSWORD" || true)"
    if [[ -n "$TOKEN" ]]; then
      echo "Setting groot's password"
      PASSWORD="$password" jq -n '{
          query: "mutation ($password: String!) { updateUser(input: {filter: {name: {eq: \"groot\"}}, set: {password: $password}}) { user { name } } }",
          variables: {password: env.PASSWORD}
        }' | graph_post /admin >/dev/null
      return
    fi
    sleep 1
  done
  echo "Couldn't sign in to Dgraph at $DGRAPH_URL. Is it forwarded, and is it this cluster's?" >&2
  exit 1
}

# graph_curl PATH ARGS...: a request as groot.
graph_curl() {
  local path="$1"
  shift
  curl -sS --fail-with-body -H @<(printf 'X-Dgraph-AccessToken: %s' "$TOKEN") "$@" "$DGRAPH_URL$path"
}

# graph_post PATH: posts the JSON on standard input, as groot, and fails on any
# GraphQL errors.
graph_post() {
  local response
  response="$(graph_curl "$1" -H 'Content-Type: application/json' --data-binary @-)"
  if jq -e 'has("errors")' <<<"$response" >/dev/null; then
    echo "Dgraph returned errors from $1:" >&2
    jq '.errors' <<<"$response" >&2
    exit 1
  fi
  printf '%s' "$response"
}
