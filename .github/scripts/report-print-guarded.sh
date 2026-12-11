#!/usr/bin/env bash
# Prints each FILE to the log inside a stop-commands block, so a workflow command in
# a scanner's report or in the vulnerability database's text, such as ::error or
# ::add-mask::, is shown as text and not run. The block ends even when a file cannot
# be read, so no later step of the job runs with commands stopped.
#
# usage: report-print-guarded.sh FILE...
# Exit codes: 0 every file was printed, 1 a file could not be read, 2 the usage is
# wrong.
set -euo pipefail

if (($# == 0)); then
  echo "usage: $0 FILE..." >&2
  exit 2
fi

token=$(openssl rand -hex 16)
status=0
echo "::stop-commands::${token}"
for file in "$@"; do
  if ! cat -- "$file"; then
    status=1
  fi
done
echo "::${token}::"
exit "$status"
