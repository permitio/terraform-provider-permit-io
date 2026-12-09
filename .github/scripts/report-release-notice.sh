#!/usr/bin/env bash
# Writes the Slack message for a release run: that the release was published, or the
# jobs that failed. A job that was skipped because an earlier one failed is not
# listed; the job that failed is. When the release was published but a later job
# failed, the message says so, since the release is out.
#
# usage: report-release-notice.sh FILE
# Reads, from the environment: RESULTS, the run's needs context as JSON, each job's
# result; TAG, the release tag; REPOSITORY, the owner/name; RUN_URL, the run's link;
# and RELEASE_URL, the release's link.
# Exit codes: 0 written, 1 a variable is not set, 2 the usage is wrong.
set -euo pipefail

if (($# != 1)); then
  echo "usage: $0 FILE" >&2
  exit 2
fi
: "${RESULTS:?RESULTS is not set}"
: "${TAG:?TAG is not set}"
: "${REPOSITORY:?REPOSITORY is not set}"
: "${RUN_URL:?RUN_URL is not set}"
: "${RELEASE_URL:?RELEASE_URL is not set}"

failed=$(jq -r 'to_entries[] | select(.value.result == "failure" or .value.result == "cancelled")
  | .key' <<<"$RESULTS" | paste -sd, -)
published=$(jq -r '.publish.result // ""' <<<"$RESULTS")

if [[ -z $failed ]]; then
  message=":rocket: ${REPOSITORY} release: ${TAG} published."
  message+=" <${RELEASE_URL}|Release> <${RUN_URL}|View the run>"
elif [[ $published == success ]]; then
  message=":rotating_light: ${REPOSITORY} release: ${TAG} published, but failed at"
  message+=" ${failed}. <${RUN_URL}|View the run>"
else
  message=":rotating_light: ${REPOSITORY} release ${TAG}: failed at ${failed}."
  message+=" <${RUN_URL}|View the run>"
fi
echo "$message" >"$1"
