#!/usr/bin/env bash
# Checks that the CI job in WORKFLOW needs every other job in that workflow. CI
# gates only the jobs in its needs, so a job it leaves out never gates a merge.
#
# usage: WORKFLOW=<file> ci-check-ci-needs.sh
# Exit codes: 0 CI needs every other job, 1 the jobs and CI's needs differ, and 2 no job
# is read.
set -euo pipefail

jobs=$(yq '.jobs | keys | .[] | select(. != "ci")' "$WORKFLOW" | sort)
needs=$(yq '.jobs.ci.needs[]' "$WORKFLOW" | sort)
if [[ -z $jobs ]]; then
  echo "::error title=CI needs::No jobs read from $WORKFLOW."
  exit 2
fi
if [[ $jobs != "$needs" ]]; then
  echo "::error title=CI needs::CI's needs must list every other job in $WORKFLOW."
  diff <(echo "$jobs") <(echo "$needs") || true
  exit 1
fi
echo "CI needs every other job: ${jobs//$'\n'/, }."
