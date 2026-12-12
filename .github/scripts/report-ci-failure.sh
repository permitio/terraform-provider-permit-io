#!/usr/bin/env bash
# Writes the Slack message for a failed CI run on a push to main: the jobs that did not
# succeed, and the run's link. A dependency-review job that was skipped is not listed,
# since it runs on pull requests only.
#
# usage: report-ci-failure.sh FILE
# Reads, from the environment: NEEDS, the needs context of checks.yml's aggregate job as
# JSON; REPOSITORY, the owner/name; and RUN_URL, the run's link.
# Exit codes: 0 written, 1 a variable is not set or the results cannot be read, 2 the
# usage is wrong.
set -euo pipefail

if (($# != 1)); then
  echo "usage: $0 FILE" >&2
  exit 2
fi
: "${NEEDS:?NEEDS is not set}"
: "${REPOSITORY:?REPOSITORY is not set}"
: "${RUN_URL:?RUN_URL is not set}"

if ! failed=$(jq -r '[to_entries[]
  | select(.value.result != "success"
    and (.key != "dependency-review" or .value.result != "skipped"))
  | "\(.key) (\(.value.result))"] | join(", ")' <<<"$NEEDS"); then
  echo "::error title=CI::Could not read the job results." >&2
  exit 1
fi

if [[ -z $failed ]]; then
  message=":x: ${REPOSITORY} CI failed on main, and no job that did not succeed was named."
else
  message=":x: ${REPOSITORY} CI failed on main. Jobs that did not succeed: ${failed}."
fi
message+=" <${RUN_URL}|View the run>"
echo "$message" >"$1"
