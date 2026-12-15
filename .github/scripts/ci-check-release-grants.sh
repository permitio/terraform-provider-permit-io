#!/usr/bin/env bash
# Checks that the tests job of CALLER, a workflow that calls WORKFLOW, grants every
# permission that WORKFLOW asks for. GitHub refuses the whole run when a called job asks
# for a permission its caller does not grant, even a job the caller skips.
#
# usage: WORKFLOW=<file> CALLER=<file> ci-check-release-grants.sh
# Exit codes: 0 the caller grants every permission, 1 a grant is missing, and 2 no
# permission or caller is read.
set -euo pipefail

if ! asked=$(yq '(.permissions, .jobs[].permissions) | select(. != null) |
  to_entries | .[] | .key + " " + .value' "$WORKFLOW" | sort -u) ||
  [[ -z $asked ]]; then
  echo "::error title=Caller permissions::No permissions read from $WORKFLOW."
  exit 2
fi
if [[ $(yq '.jobs.tests.uses' "$CALLER") != "./$WORKFLOW" ]]; then
  echo "::error title=Caller permissions::The tests job in $CALLER does not" \
    "call $WORKFLOW."
  exit 2
fi
missing=""
while read -r scope level; do
  granted=$(yq ".jobs.tests.permissions[\"$scope\"]" "$CALLER")
  case $level:$granted in
  none:* | read:read | read:write | write:write) ;;
  *) missing+="$scope: $level, " ;;
  esac
done <<<"$asked"
if [[ -n $missing ]]; then
  echo "::error title=Caller permissions::The tests job in $CALLER must grant" \
    "${missing%, }."
  exit 1
fi
echo "The tests job in $CALLER grants every permission $WORKFLOW asks for: ${asked//$'\n'/, }."
