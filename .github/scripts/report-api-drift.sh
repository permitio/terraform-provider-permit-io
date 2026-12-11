#!/usr/bin/env bash
# Writes the API spec drift check's job summary and its Slack message from the check's
# exit code. The Slack message carries the result line and the run's link only: the
# report holds text from the live spec, and that stays in the job summary.
#
# usage: report-api-drift.sh
# Reads, from the environment: STATUS, apicoverage's exit code (empty when the check
# did not run); REPOSITORY, the owner/name; RUN_URL, the run's link; and SCAN_DIR,
# which holds report.md, apicoverage's report. Writes SCAN_DIR/slack.txt. Appends the
# summary to GITHUB_STEP_SUMMARY and writes status to GITHUB_OUTPUT when those are
# set. The status is 0 when the check ran, whatever it found, and 2 when it did not.
# Exit codes: 0 written, 1 a required variable is not set.
set -euo pipefail

: "${REPOSITORY:?REPOSITORY is not set}"
: "${RUN_URL:?RUN_URL is not set}"
: "${SCAN_DIR:?SCAN_DIR is not set}"

case ${STATUS:-} in
0)
  headline=":white_check_mark:"
  result="no drift, and the coverage check passed"
  status=0
  ;;
1)
  headline=":rotating_light:"
  result="the live spec drifted or the coverage check found problems"
  status=0
  ;;
*)
  headline=":warning:"
  result="the check did not run"
  status=2
  ;;
esac

summary="Permit API spec against the vendored one: ${result}."
{
  echo "${headline} ${REPOSITORY} API spec drift check: ${result}."
  echo "<${RUN_URL}|View the run>"
} >"$SCAN_DIR/slack.txt"

if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
  {
    echo "### API spec drift check"
    echo "$summary"
    if [[ -f $SCAN_DIR/report.md ]]; then
      cat "$SCAN_DIR/report.md"
    fi
  } >>"$GITHUB_STEP_SUMMARY"
fi
if [[ -n ${GITHUB_OUTPUT:-} ]]; then
  echo "status=${status}" >>"$GITHUB_OUTPUT"
fi
