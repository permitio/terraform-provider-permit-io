#!/usr/bin/env bash
# Reads the open Dependabot alerts and the open code scanning alerts of the repository,
# and the result of the latest weekly secret scan, and writes them to a report. Each
# alert source gets a count of its open alerts, and its high and critical alerts are
# listed beneath it. A gitleaks alert has no severity, so it counts as high. A source that
# cannot be read is reported as not read. GitHub's own secret scanning alerts are not read.
#
# usage: report-security-alerts.sh
# Reads, from the environment: REPOSITORY, the owner/name; SCAN_DIR, where the report
# goes: alerts.txt; and GH_TOKEN for gh, which needs vulnerability alerts, security
# events and actions read.
# Exit codes: 0 every source was read, 1 a variable is not set, 2 a source could not be
# read.
set -euo pipefail

: "${REPOSITORY:?REPOSITORY is not set}"
: "${SCAN_DIR:?SCAN_DIR is not set}"

report="$SCAN_DIR/alerts.txt"
status=0
: >"$report"

# summarize reads one alert source. Each row the filter prints is a severity, a detail
# and a link, tab-separated, and a severity of high or critical makes the row high.
summarize() {
  local label=$1 endpoint=$2 filter=$3 rows high open detail severity link
  if ! rows=$(gh api --paginate "$endpoint" --jq "$filter"); then
    echo "${label}: not read." >>"$report"
    status=2
    return
  fi
  open=$(grep -c . <<<"$rows" || true)
  high=$(awk -F '\t' '$1 == "high" || $1 == "critical"' <<<"$rows")
  echo "${label}: ${open} open, $(grep -c . <<<"$high" || true) high or critical." >>"$report"
  if [[ -n $high ]]; then
    while IFS=$'\t' read -r severity detail link; do
      echo "  ${severity} ${detail} ${link}" >>"$report"
    done <<<"$high"
  fi
}

# The report goes to Slack, which reads &, < and > in a message's text as markup, so each
# detail from the API has them escaped.
escape='def esc: gsub("&"; "&amp;") | gsub("<"; "&lt;") | gsub(">"; "&gt;");'
summarize "Dependabot alerts" \
  "repos/${REPOSITORY}/dependabot/alerts?state=open&per_page=100" \
  "${escape}"' .[] | [.security_advisory.severity,
    (.security_vulnerability.package.name // "unknown" | esc), .html_url] | @tsv'
summarize "Code scanning alerts" \
  "repos/${REPOSITORY}/code-scanning/alerts?state=open&per_page=100" \
  "${escape}"' .[] | [(.rule.security_severity_level //
    (if .tool.name == "gitleaks" then "high" else "none" end)),
    (.rule.id | esc), .html_url] | @tsv'

if ! runs=$(gh run list --repo "$REPOSITORY" --workflow secret-scan-weekly.yml --limit 1 \
  --json conclusion,status,url); then
  echo "Secret scan: the latest weekly run was not read." >>"$report"
  status=2
else
  conclusion=$(jq -r '.[0] | if . == null then "no runs"
    elif (.conclusion // "") != "" then .conclusion
    else .status end' <<<"$runs")
  url=$(jq -r '.[0].url // empty' <<<"$runs")
  link=""
  if [[ -n $url ]]; then
    link=", <${url}|View the run>"
  fi
  echo "Secret scan: the latest weekly run's result is ${conclusion}${link}." \
    "GitHub's own secret scanning alerts are not read." >>"$report"
fi

exit "$status"
