#!/usr/bin/env bash
# Checks the results of the jobs that CI needs. Each must succeed, except that dependency
# review may be skipped on a push or a manual run, where it runs on pull requests only.
#
# usage: NEEDS=<json> EVENT=<github.event_name> EXPECTED_JOBS=<count> ci-check-needed-jobs.sh
# Exit codes: 0 every job succeeded, 1 a job did not succeed, and 2 the results of the
# wrong number of jobs arrive or cannot be read.
set -euo pipefail

if ! results=$(jq -r 'to_entries[] | "\(.key) \(.value.result)"' <<<"$NEEDS"); then
  echo "::error title=CI::Could not read the job results."
  exit 2
fi
printf '%s\n' "$results"
count=$(grep -c . <<<"$results" || true)
if [[ $count -ne $EXPECTED_JOBS ]]; then
  echo "::error title=CI::${count} job results, expected ${EXPECTED_JOBS}."
  exit 2
fi
failed=$(grep -v ' success$' <<<"$results" || true)
if [[ $EVENT == push || $EVENT == workflow_dispatch ]]; then
  failed=$(grep -vx 'dependency-review skipped' <<<"$failed" || true)
fi
if [[ -n $failed ]]; then
  echo "::error title=CI::Jobs that did not succeed: ${failed//$'\n'/, }"
  exit 1
fi
