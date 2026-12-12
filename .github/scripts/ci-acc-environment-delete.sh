#!/usr/bin/env bash
# Deletes the scratch environment of one acceptance run. A 404 means it is already gone
# and counts as deleted. Any other failure is a warning and not a failed step: the weekly
# sweep (ci-acc-environment-sweep.sh) removes an environment that stays behind.
#
# usage: ci-acc-environment-delete.sh
# Reads PERMITIO_PROJECT_API_KEY, TF_ACC_PROJECT_ID, TF_ACC_ENVIRONMENT_ID (both written
# by ci-acc-environment-create.sh) and PERMITIO_API_URL (default https://api.permit.io).
# Exit codes: 0 deleted, gone, or not deleted with a warning, 2 the inputs are wrong.
set -euo pipefail

base=${PERMITIO_API_URL:-https://api.permit.io}
for name in PERMITIO_PROJECT_API_KEY TF_ACC_PROJECT_ID TF_ACC_ENVIRONMENT_ID; do
  if [[ -z ${!name:-} ]]; then
    echo "::error title=Acceptance environment::${name} is not set." >&2
    exit 2
  fi
done

status=0
code=$(curl -sS -o /dev/null -w '%{http_code}' -X DELETE \
  --config <(printf 'header = "Authorization: Bearer %s"\n' "$PERMITIO_PROJECT_API_KEY") \
  "$base/v2/projects/$TF_ACC_PROJECT_ID/envs/$TF_ACC_ENVIRONMENT_ID") || status=$?
case "$code" in
2??)
  echo "Deleted environment $TF_ACC_ENVIRONMENT_ID."
  ;;
404)
  echo "Environment $TF_ACC_ENVIRONMENT_ID was already gone."
  ;;
*)
  echo "::warning title=Acceptance environment::Deleting environment ${TF_ACC_ENVIRONMENT_ID}" \
    "failed (curl exit ${status}, HTTP ${code:-none}). The weekly sweep (acc-sweeper.yml)" \
    "deletes it once it is more than a day old."
  ;;
esac
