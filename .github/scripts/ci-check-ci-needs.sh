#!/usr/bin/env bash
# Checks that the job AGGREGATE in WORKFLOW needs every other job in that workflow. The
# aggregate job gates only the jobs in its needs, so a job it leaves out never gates a merge.
#
# usage: WORKFLOW=<file> AGGREGATE=<job id> ci-check-ci-needs.sh
# Exit codes: 0 the job needs every other job, 1 the jobs and its needs differ, and 2 WORKFLOW
# or AGGREGATE is unset or no job is read.
set -euo pipefail

if [[ -z ${WORKFLOW:-} ]]; then
  echo "::error title=CI needs::WORKFLOW must name the workflow file to check."
  exit 2
fi
if [[ -z ${AGGREGATE:-} ]]; then
  echo "::error title=CI needs::AGGREGATE must name the aggregate job in $WORKFLOW."
  exit 2
fi
jobs=$(yq '.jobs | keys | .[] | select(. != strenv(AGGREGATE))' "$WORKFLOW" | sort)
needs=$(yq '.jobs[strenv(AGGREGATE)].needs[]' "$WORKFLOW" | sort)
if [[ -z $jobs ]]; then
  echo "::error title=CI needs::No jobs read from $WORKFLOW."
  exit 2
fi
if [[ $jobs != "$needs" ]]; then
  echo "::error title=CI needs::${AGGREGATE} must list every other job in $WORKFLOW."
  diff <(echo "$jobs") <(echo "$needs") || true
  exit 1
fi
echo "${AGGREGATE} needs every other job: ${jobs//$'\n'/, }."
