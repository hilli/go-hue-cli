#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 2 || -z "$2" ]]; then
  echo "Usage: release-notes.sh CHANGELOG VERSION" >&2
  exit 1
fi

awk -v version="$2" '
  /^## \[/ {
    if (found) exit
    if ($2 == "[" version "]") { found = 1; next }
  }
  found {
    if (!started && $0 ~ /^[[:space:]]*$/) next
    started = 1
    if ($0 ~ /[^[:space:]]/) nonempty = 1
    print
  }
  END {
    if (!found || !nonempty) {
      print "::error::Missing or empty CHANGELOG.md entry for version " version > "/dev/stderr"
      exit 1
    }
  }
' "$1"
