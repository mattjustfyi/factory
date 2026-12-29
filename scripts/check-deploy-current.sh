#!/usr/bin/env bash
# Fail unless this checkout is what should be deployed. scripts/aws-deploy.sh
# calls this first, as it applies whatever is in the folder it's run from:
#
#   1. The checkout is the latest main, with no changes to deploy/ or scripts/.
#      An older one would roll the server back.
#   2. Each pinned image was built from the current code. Between merging a
#      change and merging its pin PR, the new manifests would run old images.
#
# The second works because images.yml tags each image with the commit it built
# as well as its version: the pinned digest has to be the one tagged with the
# last commit that changed the code. The packages are public, so no login.
#
# Exits 3 when the images for the current code aren't pinned yet, which
# deploy.yml takes as "not yet", and 1 on anything else.
#
# Needs git and curl. SKIP_DEPLOY_CHECK=1 deploys without checking, which a
# roll back to older pins needs.
set -euo pipefail

if [ "${SKIP_DEPLOY_CHECK:-}" = 1 ]; then
  echo "SKIP_DEPLOY_CHECK=1: not checking the checkout or the pinned images."
  exit 0
fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# What images.yml builds on. Keep in step with its "paths" list.
CODE=(cmd internal graph go.mod go.sum build/go-service.Dockerfile .dockerignore .github/workflows/images.yml)

# stop MESSAGE [EXIT CODE]
stop() {
  echo "$1" >&2
  echo "Nothing was deployed. To deploy anyway, set SKIP_DEPLOY_CHECK=1." >&2
  exit "${2:-1}"
}

git fetch --quiet origin main || stop "Couldn't fetch main from GitHub."
head=$(git rev-parse HEAD)
main=$(git rev-parse FETCH_HEAD)
if [ "$head" != "$main" ]; then
  stop "This checkout is at ${head:0:7}, but the latest main is ${main:0:7}. Switch to main and pull."
fi
git diff --quiet HEAD -- deploy scripts ||
  stop "deploy/ or scripts/ has uncommitted changes. See: git diff HEAD -- deploy scripts"

built=$(git log -1 --format=%H -- "${CODE[@]}")

pins=$(grep -rhoE 'ghcr\.io/mattjustfyi/factory-[a-z-]+:[0-9.]+@sha256:[0-9a-f]{64}' deploy/k8s/base) ||
  stop "Found no pinned images in deploy/k8s/base."

headers=$(mktemp)
trap 'rm -f "$headers"' EXIT

for pin in $pins; do
  repo=${pin#ghcr.io/}
  repo=${repo%%:*}
  pinned=${pin##*@}

  # An anonymous token, which the registry wants even for public packages.
  token=$(curl -fsS "https://ghcr.io/token?scope=repository:$repo:pull" |
    sed -n 's/.*"token":"\([^"]*\)".*/\1/p') || token=
  [ -n "$token" ] || stop "Couldn't get a token from ghcr.io for $repo."

  status=$(curl -sS -I -o "$headers" -w '%{http_code}' \
    -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json' \
    "https://ghcr.io/v2/$repo/manifests/$built") || stop "Couldn't reach ghcr.io to check $repo."
  case "$status" in
    200) ;;
    404) stop "There's no $repo image for ${built:0:7}, the last code change, yet. Wait for the Images workflow to finish, then merge its pin PR." 3 ;;
    *) stop "ghcr.io answered $status when asked about $repo." ;;
  esac

  current=$(tr -d '\r' <"$headers" | awk 'tolower($1) == "docker-content-digest:" { print $2 }')
  if [ "$pinned" != "$current" ]; then
    stop "The pinned $repo image is older than the code (${built:0:7}). Merge the pin PR, then pull." 3
  fi
done

echo "The checkout is the latest main, and the pinned images match its code."
