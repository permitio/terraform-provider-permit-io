#!/usr/bin/env bash
# Writes the weekly security digest: the Dependabot pull requests open for at least
# 14 days, the alert report that report-security-alerts.sh wrote (the open Dependabot
# and code scanning alerts, and the latest weekly secret scan's result), the
# vulnerabilities accepted in .github/vulnscan-accept.txt, and the result of the latest
# vulnerability scan. The digest does not fail on what it reports. A list that gh cannot
# read becomes a "not read" line, and the script exits 1 after it writes the digest, so
# the digest is still posted.
#
# usage: report-security-digest.sh
# Reads, from the environment: REPOSITORY, RUN_URL, GITHUB_WORKSPACE (the checkout with
# the accept file), SCAN_DIR (which holds the alert report, alerts.txt, and where
# slack.txt is written), ALERTS_STATUS (the alert report's exit code; when it is not 0,
# or empty because the report did not run, the first line says an alert source could not
# be read), and GH_TOKEN for gh. Appends the digest to GITHUB_STEP_SUMMARY when that is
# set.
# Exit codes: 0 written, 1 a required variable is not set, or the digest was written but
# a gh call failed.
set -euo pipefail

: "${REPOSITORY:?REPOSITORY is not set}"
: "${RUN_URL:?RUN_URL is not set}"
: "${GITHUB_WORKSPACE:?GITHUB_WORKSPACE is not set}"
: "${SCAN_DIR:?SCAN_DIR is not set}"

status=0
day_seconds=86400
stale_days=14
# Slack reads &, < and > in a message's text as markup, so a title from the API has them
# escaped.
if prs=$(gh pr list --repo "$REPOSITORY" --state open --author app/dependabot --limit 200 \
  --json number,title,createdAt,url); then
  stale=$(jq -r --argjson cutoff "$((stale_days * day_seconds))" \
    'def esc: gsub("&"; "&amp;") | gsub("<"; "&lt;") | gsub(">"; "&gt;");
     [.[] | select((now - (.createdAt | fromdateiso8601)) >= $cutoff)]
     | .[] | "- <\(.url)|#\(.number)> \(.title | esc)"' <<<"$prs")
  open_count=$(jq 'length' <<<"$prs")
  stale_count=$(grep -c . <<<"$stale" || true)
  pull_requests="${open_count} open; ${stale_count} open at least ${stale_days} days:"
else
  stale=""
  pull_requests="not read."
  status=1
fi

accept_file="$GITHUB_WORKSPACE/.github/vulnscan-accept.txt"
accepted=$(grep -v -E '^[[:space:]]*(#|$)' "$accept_file" || true)
accepted_count=$(grep -c -v -E '^[[:space:]]*(#|$)' "$accept_file" || true)

if runs=$(gh run list --repo "$REPOSITORY" --workflow vuln-weekly.yml --limit 1 \
  --json conclusion,status,url,createdAt); then
  last_conclusion=$(jq -r '.[0].conclusion // .[0].status // "no runs"' <<<"$runs")
  last_url=$(jq -r '.[0].url // empty' <<<"$runs")
else
  last_conclusion="not read."
  last_url=""
  status=1
fi

{
  if [[ ${ALERTS_STATUS:-} == 0 ]]; then
    echo "Security digest for ${REPOSITORY}."
  else
    echo ":warning: Security digest for ${REPOSITORY}. An alert source could not be read," \
      "so this run fails."
  fi
  echo "*Dependabot pull requests:* ${pull_requests}"
  if [[ -n $stale ]]; then
    echo "$stale"
  fi
  if [[ -f $SCAN_DIR/alerts.txt ]]; then
    cat "$SCAN_DIR/alerts.txt"
  else
    echo "Security alerts: did not run."
  fi
  echo "*Accepted vulnerabilities:* ${accepted_count}"
  if [[ -n $accepted ]]; then
    while IFS= read -r line; do
      echo "  ${line}"
    done <<<"$accepted"
  fi
  echo "*Last vulnerability scan:* ${last_conclusion}${last_url:+ <${last_url}|View the run>}"
  echo "<${RUN_URL}|View the digest run>"
} >"$SCAN_DIR/slack.txt"

if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
  cat "$SCAN_DIR/slack.txt" >>"$GITHUB_STEP_SUMMARY"
fi
exit "$status"
