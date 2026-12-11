#!/usr/bin/env bash
# Checks that the release's tests job, in RELEASE, grants every permission that the
# workflow in WORKFLOW asks for. GitHub refuses the whole release run when a called job
# asks for a permission its caller does not grant, even a job the release skips.
#
# usage: WORKFLOW=<file> RELEASE=<file> ci-check-release-grants.sh
# Exit codes: 0 the release grants every permission, 1 a grant is missing, and 2 no
# permission or caller is read.
set -euo pipefail

if ! asked=$(yq '(.permissions, .jobs[].permissions) | select(. != null) |
  to_entries | .[] | .key + " " + .value' "$WORKFLOW" | sort -u) ||
  [[ -z $asked ]]; then
  echo "::error title=Release permissions::No permissions read from $WORKFLOW."
  exit 2
fi
if [[ $(yq '.jobs.tests.uses' "$RELEASE") != "./$WORKFLOW" ]]; then
  echo "::error title=Release permissions::The tests job in $RELEASE does not" \
    "call $WORKFLOW."
  exit 2
fi
missing=""
while read -r scope level; do
  granted=$(yq ".jobs.tests.permissions[\"$scope\"]" "$RELEASE")
  case $level:$granted in
  none:* | read:read | read:write | write:write) ;;
  *) missing+="$scope: $level, " ;;
  esac
done <<<"$asked"
if [[ -n $missing ]]; then
  echo "::error title=Release permissions::The tests job in $RELEASE must grant" \
    "${missing%, }."
  exit 1
fi
echo "The release grants every permission test.yml asks for: ${asked//$'\n'/, }."
