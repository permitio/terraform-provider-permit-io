#!/usr/bin/env bash
# Posts the text of FILE to the Slack incoming webhook in SLACK_WEBHOOK_URL, and
# fails unless Slack answers ok. The URL reaches curl through a config file that bash
# writes with printf, so it is never in a process's arguments.
#
# usage: report-post-slack.sh FILE
# Reads SLACK_WEBHOOK_URL, and SECRET_NAME, the name of the secret for the error
# message when the URL is empty.
# Exit codes: 0 posted, 1 not posted (the URL is empty, or Slack did not answer ok),
# 2 the usage is wrong.
set -euo pipefail

if (($# != 1)) || [[ ! -f $1 ]]; then
  echo "usage: $0 FILE, with FILE a file to post" >&2
  exit 2
fi

if [[ -z ${SLACK_WEBHOOK_URL:-} ]]; then
  echo "::error title=Slack::${SECRET_NAME:-The Slack webhook secret} is not set, so the" \
    "message was not posted."
  exit 1
fi

response=$(jq -Rs '{text: .}' "$1" |
  curl -fsS --retry 3 -X POST -H 'Content-Type: application/json' \
    --config <(printf 'url = "%s"\n' "$SLACK_WEBHOOK_URL") --data @-) || response=
if [[ $response != ok ]]; then
  echo "::error title=Slack::Slack did not accept the message;" \
    "it answered '${response:-no response}'."
  exit 1
fi
echo "Posted the message to Slack."
