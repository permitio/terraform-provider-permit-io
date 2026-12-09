#!/usr/bin/env bash
# Scans the whole git history for secrets with gitleaks and TruffleHog, and writes
# the report. gitleaks's findings go to a SARIF file that the workflow uploads to code
# scanning. TruffleHog reports only the secrets it verified, by calling the service the
# secret belongs to, and prints each one's detector, commit, file, line and redacted
# value, never the raw secret. A verified secret, or a scan that did not complete,
# fails the run; gitleaks's findings alone do not, since code scanning keeps them.
#
# usage: report-secret-scan.sh
# Reads, from the environment: GITLEAKS and TRUFFLEHOG, the binaries; GITHUB_WORKSPACE,
# the checkout with its full history; REPOSITORY and RUN_URL; and SCAN_DIR, where the
# report goes: gitleaks.sarif, findings.txt (the printed results) and slack.txt. The
# gitleaks config is .gitleaks.toml in the checkout, when that file exists. Appends
# the summary to GITHUB_STEP_SUMMARY and writes status to GITHUB_OUTPUT when those are
# set: 0 when nothing verified was found and both scans completed, 1 when a secret
# verified, 2 when a scan did not complete.
# Exit codes: 0 written, 1 a required variable is not set.
set -euo pipefail

: "${GITLEAKS:?GITLEAKS is not set}"
: "${TRUFFLEHOG:?TRUFFLEHOG is not set}"
: "${GITHUB_WORKSPACE:?GITHUB_WORKSPACE is not set}"
: "${REPOSITORY:?REPOSITORY is not set}"
: "${RUN_URL:?RUN_URL is not set}"
: "${SCAN_DIR:?SCAN_DIR is not set}"

config=()
if [[ -f $GITHUB_WORKSPACE/.gitleaks.toml ]]; then
  config=(--config "$GITHUB_WORKSPACE/.gitleaks.toml")
fi
gitleaks_status=0
"$GITLEAKS" git --no-banner --redact --exit-code 0 ${config[@]+"${config[@]}"} \
  --report-format sarif --report-path "$SCAN_DIR/gitleaks.sarif" "$GITHUB_WORKSPACE" \
  >"$SCAN_DIR/gitleaks.log" 2>&1 || gitleaks_status=$?

trufflehog_status=0
"$TRUFFLEHOG" git "file://${GITHUB_WORKSPACE}" --results=verified --json --no-update \
  --fail >"$SCAN_DIR/trufflehog.json" 2>"$SCAN_DIR/trufflehog.err" || trufflehog_status=$?

findings=0
if [[ $gitleaks_status == 0 && -f $SCAN_DIR/gitleaks.sarif ]]; then
  findings=$(jq '[.runs[].results[]?] | length' "$SCAN_DIR/gitleaks.sarif")
fi

verified=0
: >"$SCAN_DIR/findings.txt"
if [[ $trufflehog_status == 183 ]]; then
  jq -r '[.DetectorName, (.SourceMetadata.Data.Git.commit // "?"),
    (.SourceMetadata.Data.Git.file // "?"),
    ((.SourceMetadata.Data.Git.line // 0) | tostring), (.Redacted // "")] | join(" ")' \
    "$SCAN_DIR/trufflehog.json" >"$SCAN_DIR/findings.txt"
  verified=$(wc -l <"$SCAN_DIR/findings.txt" | tr -d ' ')
fi

if [[ $gitleaks_status != 0 || ($trufflehog_status != 0 && $trufflehog_status != 183) ]]; then
  status=2
  headline=":warning:"
elif ((verified > 0)); then
  status=1
  headline=":rotating_light:"
elif ((findings > 0)); then
  status=0
  headline=":rotating_light:"
else
  status=0
  headline=":white_check_mark:"
fi

gitleaks_line="gitleaks: ${findings} findings in the history, for code scanning."
if [[ $gitleaks_status != 0 ]]; then
  gitleaks_line="gitleaks: did not complete."
fi
trufflehog_line="TruffleHog: ${verified} verified secrets in the history."
if [[ $trufflehog_status != 0 && $trufflehog_status != 183 ]]; then
  trufflehog_line="TruffleHog: did not complete."
fi
{
  echo "${headline} ${REPOSITORY} secret scan of the full history"
  echo "$gitleaks_line"
  echo "$trufflehog_line"
  echo "<${RUN_URL}|View the run>"
} >"$SCAN_DIR/slack.txt"

if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
  {
    echo "### Secret scan of the full history"
    echo "$gitleaks_line"
    echo "$trufflehog_line"
    echo "Verified results are listed in the job log, redacted."
  } >>"$GITHUB_STEP_SUMMARY"
fi
if [[ -n ${GITHUB_OUTPUT:-} ]]; then
  echo "status=${status}" >>"$GITHUB_OUTPUT"
fi
