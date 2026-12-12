#!/usr/bin/env bash
# Runs the skill tests in skills/tests and fails when fewer than MIN_TESTS ran, so a test
# module that stops loading does not pass with no tests.
#
# usage: MIN_TESTS=<count> ci-run-skill-tests.sh, run from the repository root
# Exit codes: 0 the tests passed and at least MIN_TESTS ran; 1 a test failed or fewer
# than MIN_TESTS ran; 2 no test ran, or MIN_TESTS is not a number.
set -euo pipefail

if [[ ! ${MIN_TESTS:-} =~ ^[0-9]+$ ]]; then
  echo "::error title=Skill tests::MIN_TESTS is not a number: '${MIN_TESTS:-}'." >&2
  exit 2
fi

log=$(mktemp)
trap 'rm -f "$log"' EXIT
status=0
python -W error -m unittest discover -s skills/tests -v 2>&1 | tee "$log" || status=$?
ran=$(sed -n 's/^Ran \([0-9]*\) tests\{0,1\} in .*/\1/p' "$log")
if [[ -z $ran || $ran -eq 0 ]]; then
  echo "::error title=Skill tests::No skill test ran."
  exit 2
fi
if [[ $status -ne 0 ]]; then
  exit 1
fi
if ((ran < MIN_TESTS)); then
  echo "::error title=Skill tests::${ran} tests ran, expected at least ${MIN_TESTS}."
  exit 1
fi
echo "${ran} skill tests passed."
