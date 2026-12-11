#!/usr/bin/env bash
# Scans the commits an event brings in for secrets with gitleaks, which must be on
# PATH, and fails when it finds one. Output is redacted.
#
# The range comes from the environment the secret scan job sets:
#   EVENT_NAME     github.event_name
#   PR_BASE_SHA    the pull request's base commit (pull_request)
#   PR_HEAD_SHA    the pull request's head commit (pull_request)
#   PUSH_BEFORE    the commit the ref was at before the push (push); all zeros for a new ref
#   HEAD_SHA       the commit that was checked out
# A pull request scans PR_BASE_SHA..PR_HEAD_SHA. A push scans PUSH_BEFORE..HEAD_SHA,
# or origin/main..HEAD for a new ref. A manual run scans origin/main..HEAD. The
# checkout must hold full history: a shallow checkout has no commits to scan.
#
# Exit codes: 0 no secret found, or the range has no commits on a push or a manual
# run, 1 gitleaks found a secret, and 2 the range could not be scanned, such as a
# pull request with no commits, which means the scan did not run.
set -euo pipefail

readonly ZERO_SHA=0000000000000000000000000000000000000000

case $EVENT_NAME in
pull_request)
  base=$PR_BASE_SHA
  head=$PR_HEAD_SHA
  ;;
push)
  base=$PUSH_BEFORE
  if [[ $base == "$ZERO_SHA" ]]; then
    base=origin/main
  fi
  head=$HEAD_SHA
  ;;
workflow_dispatch)
  base=origin/main
  head=$HEAD_SHA
  ;;
*)
  echo "::error title=Secret scan::No commit range for the ${EVENT_NAME} event."
  exit 2
  ;;
esac

if ! commits=$(git rev-list --count "$base..$head"); then
  echo "::error title=Secret scan::Could not list the commits in ${base}..${head}. The" \
    "checkout needs full history (fetch-depth: 0)."
  exit 2
fi
if [[ $commits -eq 0 ]]; then
  if [[ $EVENT_NAME == pull_request ]]; then
    echo "::error title=Secret scan::No commits in ${base}..${head}, so nothing was scanned."
    exit 2
  fi
  echo "::notice title=Secret scan::No commits in ${base}..${head}; nothing to scan."
  exit 0
fi

echo "Scanning ${commits} commits in ${base}..${head}."
config=()
if [[ -f .gitleaks.toml ]]; then
  config=(--config .gitleaks.toml)
fi
report=${RUNNER_TEMP:-${TMPDIR:-/tmp}}/gitleaks-range.json
status=0
gitleaks git --redact --no-banner "${config[@]}" --report-format json --report-path "$report" \
  --log-opts="$base..$head" . || status=$?
# Each finding's rule, place and commit. File names come from the commits, so they print
# inside stop-commands.
if [[ $status -ne 0 && -s $report ]]; then
  findings=${report%.json}.txt
  if jq -r '.[] | "\(.RuleID) in \(.File):\(.StartLine), commit \(.Commit)"' "$report" \
    >"$findings"; then
    "$(dirname "$0")/report-print-guarded.sh" "$findings" || true
  fi
fi
exit "$status"
