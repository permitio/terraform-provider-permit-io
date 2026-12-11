#!/usr/bin/env bash
# Writes the weekly security digest: the Dependabot pull requests open for at least
# 14 days, the vulnerabilities accepted in .github/vulnscan-accept.txt, and the result
# of the latest vulnerability scan. The digest is informational and does not fail the
# run; the run fails only when the digest cannot be read or posted.
#
# usage: report-security-digest.sh
# Reads, from the environment: REPOSITORY, RUN_URL, GITHUB_WORKSPACE (the checkout with
# the accept file), SCAN_DIR (where slack.txt is written), and GH_TOKEN for gh. Appends
# the digest to GITHUB_STEP_SUMMARY when that is set.
# Exit codes: 0 written, 1 a required variable is not set or a gh call failed.
set -euo pipefail

: "${REPOSITORY:?REPOSITORY is not set}"
: "${RUN_URL:?RUN_URL is not set}"
: "${GITHUB_WORKSPACE:?GITHUB_WORKSPACE is not set}"
: "${SCAN_DIR:?SCAN_DIR is not set}"

day_seconds=86400
stale_days=14
prs=$(gh pr list --repo "$REPOSITORY" --state open --author app/dependabot --limit 200 \
  --json number,title,createdAt,url)
stale=$(jq -r --argjson cutoff "$((stale_days * day_seconds))" \
  '[.[] | select((now - (.createdAt | fromdateiso8601)) >= $cutoff)]
   | .[] | "- <\(.url)|#\(.number)> \(.title)"' <<<"$prs")
open_count=$(jq 'length' <<<"$prs")

accept_file="$GITHUB_WORKSPACE/.github/vulnscan-accept.txt"
accepted=$(grep -v -E '^[[:space:]]*(#|$)' "$accept_file" || true)
accepted_count=$(grep -c -v -E '^[[:space:]]*(#|$)' "$accept_file" || true)

runs=$(gh run list --repo "$REPOSITORY" --workflow vuln-weekly.yml --limit 1 \
  --json conclusion,status,url,createdAt)
last_conclusion=$(jq -r '.[0].conclusion // .[0].status // "no runs"' <<<"$runs")
last_url=$(jq -r '.[0].url // empty' <<<"$runs")

{
  echo "Security digest for ${REPOSITORY}."
  echo "*Dependabot:* ${open_count} open; $(grep -c . <<<"$stale" || true) open at least ${stale_days} days:"
  if [[ -n $stale ]]; then
    echo "$stale"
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
