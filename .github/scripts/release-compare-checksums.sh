#!/usr/bin/env bash
# Checks that the checksums of the build that was scanned match the checksums of the
# build in dist. The publish job publishes the build in dist, so a difference means
# the scanned build is not the one being released, and the run fails.
#
# usage: release-compare-checksums.sh SUMS CHECKED
# SUMS is the checksum file in dist. CHECKED is where the scanned checksums are written
# so the workflow can show the difference. The scanned checksums come in the
# CHECKED_SUMS environment variable.
# Exit codes: 0 match, 1 the checksums differ, 2 usage or no scanned checksums.
set -euo pipefail

if (($# != 2)); then
  echo "usage: $0 SUMS CHECKED" >&2
  exit 2
fi
sums=$1
checked=$2

if [[ -z ${CHECKED_SUMS:-} ]]; then
  echo "::error title=Release::The artifacts job passed on no checksums."
  exit 2
fi
printf '%s\n' "$CHECKED_SUMS" >"$checked"
if ! cmp "$checked" "$sums"; then
  diff "$checked" "$sums" || true
  echo "::error title=Release::The signed build differs from the build that was scanned."
  exit 1
fi
