#!/usr/bin/env bash
# Throwaway script to test the review workflow. Not for merging.
set -euo pipefail

# Print how many lines each file passed in has.
for f in "$@"; do
  lines=$(wc -l < "$file")
  echo "$f: $lines lines"
done
