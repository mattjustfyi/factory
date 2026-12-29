#!/usr/bin/env bash
# Hand out local kind clusters, each running the whole factory, so several
# sessions can test at once without changing each other's.
#
#   scripts/cluster.sh claim [label] [--with grafana,console]
#                                      set up a free cluster from this checkout
#                                      and print its name. The label says what
#                                      it's for, such as "ai chatbot". --with
#                                      starts services that are otherwise off,
#                                      to save memory: Grafana (about 500 MB)
#                                      and Redpanda Console. If this session
#                                      already has a cluster, prints its name
#                                      and starts any --with services in it
#   scripts/cluster.sh release [name]  delete this session's cluster, or the
#                                      named one, and everything in it. Add
#                                      --force if another session claimed it
#   scripts/cluster.sh list            show the clusters and who has them
#   scripts/cluster.sh mine            print the name of this session's cluster
#
# Clusters are cluster-1, cluster-2 and so on. claim fails if they're all in
# use, or if this machine is short of memory. It takes a few minutes, longer
# the first time. The clusters use the same ports, each on its own address,
# which claim and list show. Only the cluster's name goes to standard output.
#
# Settings, from the environment:
#   FACTORY_MAX_CLUSTERS   how many there can be (3)
#   FACTORY_MIN_MEMORY_GB  memory that must be available to start one (3)
#
# Needs Linux, Docker, kind, kubectl, Helm, curl and jq.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAX="${FACTORY_MAX_CLUSTERS:-3}"
MIN_MEMORY_GB="${FACTORY_MIN_MEMORY_GB:-3}"
# A folder for each claimed cluster, saying who has it. Next to kubectl's
# config, so every checkout and worktree shares it.
CLAIMS="$HOME/.kube/factory-clusters"
# Claude Code sets this in every command it runs. Empty in your own terminal.
SESSION="${CLAUDE_CODE_SESSION_ID:-}"

# shellcheck source=scripts/kind-cluster.sh
source "$ROOT/scripts/kind-cluster.sh"

usage() {
  echo "Usage: $0 claim [label] [--with grafana,console] | release [name] [--force] | list | mine" >&2
  exit 1
}

field() { cat "$CLAIMS/$1/$2" 2>/dev/null || true; }

exists() { grep -qxF "$1" <<<"$(kind get clusters 2>/dev/null)"; }

# Prints the cluster this session has claimed, if any. A terminal has no
# session to go by, so there it never finds one.
find_mine() {
  local dir
  [[ -n "$SESSION" ]] || return 0
  for dir in "$CLAIMS"/*/; do
    if [[ "$(cat "$dir/session" 2>/dev/null)" == "$SESSION" ]]; then
      basename "$dir"
      return
    fi
  done
}

# Where to find this session: a link if it's on claude.ai, or else the command
# that reopens it.
session_link() {
  local remote="${CLAUDE_CODE_REMOTE_SESSION_ID:-${CLAUDE_CODE_BRIDGE_SESSION_ID:-}}"
  if [[ -n "$remote" ]]; then
    echo "https://claude.ai/code/session_${remote#*_}"
  elif [[ -n "$SESSION" ]]; then
    echo "claude --resume $SESSION"
  else
    echo "claimed from a terminal"
  fi
}

# Prints where to reach everything in a cluster. The ports are in
# deploy/kind/cluster.yaml.
addresses() {
  local host
  host="$(kind_host "$1")"
  echo "  page:        http://$host:8081"
  echo "  Dgraph:      http://$host:8080"
  echo "  Restate:     http://$host:9070, and $host:8085 to send calls"
  echo "  mixer-1:     http://$host:8083"
  echo "  Grafana:     http://$host:3000, if started"
  echo "  Console:     http://$host:8082, if started"
}

# When a session last did something, from its transcript on this machine.
last_active() {
  local file
  for file in "$HOME"/.claude/projects/*/"$1".jsonl; do
    if [[ -n "$1" && -f "$file" ]]; then
      echo "$((($(date +%s) - $(stat -c %Y "$file")) / 60)) minutes ago"
      return
    fi
  done
  echo "unknown"
}

list() {
  local name found=
  for name in $({ kind get clusters 2>/dev/null; ls "$CLAIMS" 2>/dev/null; } | sort -u); do
    if [[ ! -d "$CLAIMS/$name" ]]; then
      # Leave out clusters that are nothing to do with this project.
      if [[ "$name" == factory || "$name" =~ ^cluster-[0-9]+$ ]]; then
        found=1
        echo "$name: nobody has claimed it. Delete it with: kind delete cluster --name $name"
      fi
      continue
    fi
    found=1
    echo "$name: $(field "$name" label)"
    echo "  state:       $(if [[ ! -f "$CLAIMS/$name/ready" ]]; then echo "being set up"; elif exists "$name"; then echo "ready"; else echo "gone, but still claimed"; fi)"
    addresses "$name"
    echo "  branch:      $(field "$name" branch)"
    echo "  claimed:     $(field "$name" claimed)"
    echo "  session:     $(field "$name" link)"
    echo "  last active: $(last_active "$(field "$name" session)")"
  done
  if [[ -z "$found" ]]; then echo "No clusters."; fi
}

# Copies an image that's pinned by digest from this machine into the cluster,
# downloading it only the first time, so each new cluster doesn't download
# them all again.
load_pinned() {
  local ref="$1" tagged="${1%@*}" name
  docker image inspect "$ref" >/dev/null 2>&1 || docker pull -q "$ref"
  docker tag "$ref" "$tagged"
  # The full name, which is what the cluster looks images up by.
  name="$tagged"
  case "${name%%/*}" in
    "$name") name="docker.io/library/$name" ;;
    *.*) ;;
    *) name="docker.io/$name" ;;
  esac
  docker save "$tagged" | docker exec -i "$CLUSTER-control-plane" ctr -n k8s.io images import - >/dev/null
  docker exec "$CLUSTER-control-plane" ctr -n k8s.io images tag --force "$name" "${name%:*}@${ref#*@}" >/dev/null
}

# Prints the images deploy/k8s/local pins by digest.
pinned_images() {
  kubectl kustomize "$ROOT/deploy/k8s/local" | awk '$1 == "image:" && $2 ~ /@sha256:/ {print $2}' | sort -u
}

# start_extras SERVICE...: starts services that are off by default.
start_extras() {
  local service deployment pattern
  for service in "$@"; do
    case "$service" in
      grafana) deployment=telemetry pattern=/otel-lgtm: ;;
      console) deployment=redpanda-console pattern=/console: ;;
    esac
    echo "Starting $service"
    load_pinned "$(pinned_images | grep -F "$pattern")"
    kubectl --context "kind-$CLUSTER" -n factory scale "deployment/$deployment" --replicas=1
    kubectl --context "kind-$CLUSTER" -n factory rollout status "deployment/$deployment" --timeout=5m
  done
}

delete_cluster() {
  kind delete cluster --name "$1"
  docker image rm "factory-"{hub,webapp,audit,machine-sim}":$1" >/dev/null 2>&1 || true
  rm -rf "${CLAIMS:?}/$1"
}

set_up() {
  local context="kind-$CLUSTER" previous image program gateway
  local -a pinned
  local kube=(kubectl --context "$context" -n factory)

  # kind makes each new cluster kubectl's default. Put the old one back, so a
  # plain kubectl elsewhere doesn't move to this one. One at a time, or two
  # claims could each put the other's back.
  (
    flock 9
    previous="$(kubectl config current-context 2>/dev/null || true)"
    sed -e "s/CLUSTER_NAME/$CLUSTER/" -e "s/CLUSTER_IP/$(kind_ip "$CLUSTER")/" "$ROOT/deploy/kind/cluster.yaml" |
      kind create cluster --config - || {
      # Each cluster uses many inotify instances, and Linux's default of 128
      # runs out at the second. kind's error doesn't say so.
      if (($(cat /proc/sys/fs/inotify/max_user_instances) < 512)); then
        echo "This machine may be out of inotify instances. Raise the limits, then claim again (see \"Running it locally\" in the README)."
      fi
      exit 1
    }
    if [[ -n "$previous" ]]; then
      kubectl config use-context "$previous"
    else
      kubectl config unset current-context
    fi
  ) 9>"$CLAIMS/.lock"

  echo "Building the factory's images"
  for program in hub webapp audit machine-sim; do
    docker build -q -f "$ROOT/build/go-service.Dockerfile" --build-arg "PROGRAM=$program" \
      -t "factory-$program:$CLUSTER" "$ROOT"
    kind_load "$program"
  done

  echo "Copying the other images in"
  # Not the ones start_extras copies when they're wanted: Grafana's is 4 GB.
  mapfile -t pinned < <(pinned_images | grep -vF -e /otel-lgtm: -e /console:)
  # Restate's is in the Helm chart's settings instead.
  pinned+=("$(awk '$1 == "repository:" {r = $2} $1 == "tag:" {t = $2} $1 == "digest:" {d = $2}
    END {gsub(/"/, "", t); gsub(/"/, "", d); print r ":" t "@" d}' "$ROOT/deploy/restate/values.yaml")")
  for image in "${pinned[@]}"; do load_pinned "$image"; done

  # The passwords go in before the pods that read them, which would otherwise
  # fail and wait to retry.
  kubectl --context "$context" apply -f "$ROOT/deploy/k8s/base/namespace.yaml"
  KIND_CLUSTER="$CLUSTER" "$ROOT/scripts/graph-secrets.sh" kind
  # The network policies for the ports let in this machine alone, by its
  # address on kind's Docker network.
  gateway="$(docker network inspect kind -f '{{range .IPAM.Config}}{{println .Gateway}}{{end}}' | grep -m1 -F .)" || true
  if [[ ! "$gateway" =~ ^[0-9]+(\.[0-9]+){3}$ ]]; then
    echo "Couldn't find the IPv4 gateway of kind's Docker network (got \"$gateway\")." >&2
    exit 1
  fi
  kubectl kustomize "$ROOT/deploy/k8s/local" | sed "s#172\.18\.0\.1/32#$gateway/32#" |
    kubectl --context "$context" apply -f -

  "${kube[@]}" rollout status statefulset/redpanda --timeout=5m
  KUBE_CONTEXT="$context" "$ROOT/scripts/redpanda-topics.sh"
  KUBE_CONTEXT="$context" "$ROOT/scripts/restate-install.sh"
  "${kube[@]}" rollout status statefulset/dgraph --timeout=5m

  # The port can take a moment after the pod is ready. Give up if it doesn't
  # open, as the load has no time limit of its own.
  if ! curl -sf -o /dev/null --max-time 2 --retry 15 --retry-all-errors --retry-delay 1 \
    "http://$(kind_ip "$CLUSTER"):8080/health"; then
    echo "Dgraph is running, but nothing answers at $(kind_ip "$CLUSTER"):8080. Is a network policy blocking it? See deploy/k8s/local/ports.yaml." >&2
    exit 1
  fi
  KIND_CLUSTER="$CLUSTER" "$ROOT/scripts/graph-load.sh" kind

  "${kube[@]}" rollout status deployment --timeout=5m
  KUBE_CONTEXT="$context" "$ROOT/scripts/restate-setup.sh"
}

claim() {
  local n name available label="" service
  local -a extras=()
  while (($#)); do
    case "$1" in
      --with)
        IFS=, read -ra extras <<<"${2:-}"
        if [[ ${#extras[@]} == 0 ]]; then usage; fi
        shift
        ;;
      -*) usage ;;
      *) label="$1" ;;
    esac
    shift
  done
  for service in ${extras[@]+"${extras[@]}"}; do
    if [[ "$service" != grafana && "$service" != console ]]; then
      echo "--with takes grafana and console, not $service." >&2
      exit 1
    fi
  done

  CLUSTER="$(find_mine)"
  if [[ -n "$CLUSTER" ]]; then
    if [[ ! -f "$CLAIMS/$CLUSTER/ready" ]] || ! exists "$CLUSTER"; then
      echo "This session has $CLUSTER, but it isn't ready. If it's not still being set up, release it and claim again." >&2
      exit 1
    fi
    start_extras ${extras[@]+"${extras[@]}"} >&2
    echo "$CLUSTER"
    return
  fi

  available="$(awk '/^MemAvailable:/ {print int($2 / 1024 / 1024)}' /proc/meminfo)"
  if ((available < MIN_MEMORY_GB)); then
    { echo "Only $available GB of memory is available, and a new cluster needs $MIN_MEMORY_GB. Release one first:"; list; } >&2
    exit 1
  fi

  mkdir -p "$CLAIMS"
  for ((n = 1; n <= MAX; n++)); do
    name="cluster-$n"
    if exists "$name"; then continue; fi
    # mkdir fails if the folder is there, so two sessions can't both get it.
    if mkdir "$CLAIMS/$name" 2>/dev/null; then
      CLUSTER="$name"
      break
    fi
  done
  if [[ -z "$CLUSTER" ]]; then
    { echo "All $MAX clusters are in use. Release one first:"; list; } >&2
    exit 1
  fi

  # If anything below fails or is stopped, leave nothing half made.
  trap 'if [[ ! -f "$CLAIMS/$CLUSTER/ready" ]]; then
      echo "Setting up $CLUSTER failed, so it was deleted." >&2
      delete_cluster "$CLUSTER" >&2
    fi' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  echo "$SESSION" >"$CLAIMS/$CLUSTER/session"
  session_link >"$CLAIMS/$CLUSTER/link"
  echo "${label:-no label}" >"$CLAIMS/$CLUSTER/label"
  git -C "$ROOT" branch --show-current >"$CLAIMS/$CLUSTER/branch"
  date '+%Y-%m-%d %H:%M' >"$CLAIMS/$CLUSTER/claimed"

  echo "Setting up $CLUSTER" >&2
  set_up >&2
  start_extras ${extras[@]+"${extras[@]}"} >&2
  touch "$CLAIMS/$CLUSTER/ready"
  { echo "$CLUSTER is ready."; addresses "$CLUSTER"; } >&2
  echo "$CLUSTER"
}

release() {
  local name="" force="" arg
  for arg in "$@"; do
    case "$arg" in
      --force) force=1 ;;
      -*) usage ;;
      *) name="$arg" ;;
    esac
  done
  name="${name:-$(find_mine)}"
  if [[ -z "$name" ]]; then
    echo "This session has no cluster. To release another, name it:" >&2
    list >&2
    exit 1
  fi
  # Also keeps a mistyped name from deleting some other folder.
  if [[ ! "$name" =~ ^cluster-[0-9]+$ || ! -d "$CLAIMS/$name" ]]; then
    echo "$name isn't a claimed cluster." >&2
    exit 1
  fi
  if [[ "$(field "$name" session)" != "$SESSION" && -z "$force" ]]; then
    { echo "$name belongs to another session. Add --force to delete it anyway."; list; } >&2
    exit 1
  fi
  delete_cluster "$name"
  echo "Released $name"
}

command="${1:-}"
shift || true
case "$command" in
  claim) claim "$@" ;;
  release) release "$@" ;;
  list) list ;;
  mine)
    CLUSTER="$(find_mine)"
    if [[ -z "$CLUSTER" ]]; then
      echo "No kind cluster. Claim one with scripts/cluster.sh claim, or set KIND_CLUSTER to use a particular one." >&2
      exit 1
    fi
    echo "$CLUSTER"
    ;;
  *) usage ;;
esac
