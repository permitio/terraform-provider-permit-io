#!/usr/bin/env bash
# Runs a command and prints its output inside a stop-commands block, so a workflow
# command in that output, such as ::add-mask:: or ::error::, is shown as text and not
# run. The exit code is the command's, so a failed command still fails the step.
#
# usage: report-run-guarded.sh COMMAND [ARG...]
# Exit codes: the command's, or 2 when no command is given.
set -euo pipefail

if (($# == 0)); then
  echo "usage: $0 COMMAND [ARG...]" >&2
  exit 2
fi

status=0
output=$("$@" 2>&1) || status=$?
token=$(openssl rand -hex 16)
echo "::stop-commands::${token}"
printf '%s\n' "$output"
echo "::${token}::"
exit "$status"
