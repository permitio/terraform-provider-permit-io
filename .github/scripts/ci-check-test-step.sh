#!/usr/bin/env bash
# Checks that the acceptance leg of Terraform LABEL ran exactly one test step: a step
# whose id starts with tests-. STEPS is the toJSON of the job's steps.
#
# usage: LABEL=<terraform label> STEPS=<json> ci-check-test-step.sh
# Exit codes: 0 one step ran, 1 more than one ran, and 2 no step ran or the outcomes
# cannot be read.
set -euo pipefail

if ! succeeded=$(jq -r '[to_entries[] | select(.key | startswith("tests-")) |
  select(.value.outcome == "success") | .key] | join(" ")' <<<"$STEPS"); then
  echo "::error title=Acceptance tests::Could not read the step outcomes."
  exit 2
fi
read -ra ran <<<"$succeeded"
case ${#ran[@]} in
1)
  echo "Terraform ${LABEL} ran its tests in step ${ran[0]}."
  ;;
0)
  echo "::error title=Acceptance tests::No test step ran for Terraform" \
    "${LABEL}. Give the leg a step with an id that starts with tests- and an" \
    "if that matches its label."
  exit 2
  ;;
*)
  echo "::error title=Acceptance tests::Test steps ${ran[*]} all ran for" \
    "Terraform ${LABEL}; give each label one step."
  exit 1
  ;;
esac
