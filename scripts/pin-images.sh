#!/usr/bin/env bash
# Point the pins of our own images in deploy/k8s/base at a new version and
# digest. The pin job in .github/workflows/images.yml runs this; it only edits
# the files, so it's safe to run by hand too.
#
# Changes nothing unless every pin is there exactly once, and never moves a pin
# to an older version.
#
# Usage: scripts/pin-images.sh VERSION WEBAPP_DIGEST MACHINE_SIM_DIGEST HUB_DIGEST AUDIT_DIGEST
#   for example: scripts/pin-images.sh 1.0.7 sha256:… sha256:… sha256:… sha256:…
# PIN_ROOT points it at another copy of the repo (default: this one).
#
# Exits 0 when the files now pin VERSION (changed or already so), 3 when a file
# pins something newer and all were left alone, and 1 on an error.
set -euo pipefail

if [ $# -ne 5 ]; then
  echo "Usage: $0 VERSION WEBAPP_DIGEST MACHINE_SIM_DIGEST HUB_DIGEST AUDIT_DIGEST" >&2
  exit 1
fi

VERSION=$1
ROOT="${PIN_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"

IMAGES=(ghcr.io/mattjustfyi/factory-webapp ghcr.io/mattjustfyi/factory-machine-sim ghcr.io/mattjustfyi/factory-hub ghcr.io/mattjustfyi/factory-audit)
FILES=(deploy/k8s/base/webapp.yaml deploy/k8s/base/machine-sim/template/machine-sim.yaml deploy/k8s/base/hub.yaml deploy/k8s/base/audit/audit.yaml)
DIGESTS=("$2" "$3" "$4" "$5")

version_re='[0-9]+\.[0-9]+\.[0-9]+'
digest_re='sha256:[0-9a-f]{64}'

if [[ ! "$VERSION" =~ ^$version_re$ ]]; then
  echo "Not a version: $VERSION" >&2
  exit 1
fi

# Check everything before writing anything, so a failure leaves every file as
# it was.
older=
for i in "${!IMAGES[@]}"; do
  image=${IMAGES[$i]}
  file="$ROOT/${FILES[$i]}"

  if [[ ! "${DIGESTS[$i]}" =~ ^$digest_re$ ]]; then
    echo "Not a sha256 digest for $image: ${DIGESTS[$i]}" >&2
    exit 1
  fi

  # Every "image:" line naming this image counts, so a second one in any form
  # is an error too.
  lines=$(grep -E "^[[:space:]]*image:[[:space:]]*${image}[:@]" "$file" || true)
  count=$(grep -c . <<<"$lines" || true)
  if [ "$count" -ne 1 ]; then
    echo "Expected one pin of $image in ${FILES[$i]}, found $count." >&2
    exit 1
  fi
  if [[ ! "$lines" =~ ${image}:($version_re)@${digest_re}[[:space:]]*$ ]]; then
    echo "The pin of $image in ${FILES[$i]} isn't image:version@sha256:digest: $lines" >&2
    exit 1
  fi

  pinned=${BASH_REMATCH[1]}
  if [ "$pinned" != "$VERSION" ] &&
    [ "$(printf '%s\n%s\n' "$pinned" "$VERSION" | sort -V | tail -n 1)" = "$pinned" ]; then
    echo "${FILES[$i]} pins $pinned, which is newer than $VERSION."
    older=yes
  fi
done

if [ -n "$older" ]; then
  echo "Left every pin as it was."
  exit 3
fi

for i in "${!IMAGES[@]}"; do
  image=${IMAGES[$i]}
  sed -i -E "s#^([[:space:]]*image:[[:space:]]*)$image:$version_re@$digest_re#\1$image:$VERSION@${DIGESTS[$i]}#" \
    "$ROOT/${FILES[$i]}"
  echo "${FILES[$i]}: $image:$VERSION@${DIGESTS[$i]}"
done
