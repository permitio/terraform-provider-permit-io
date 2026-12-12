#!/usr/bin/env bash
# Creates the scratch environment of one acceptance run in the project of the CI key, then
# reads the environment's own API key. The environment's ID and its project's ID go to
# GITHUB_ENV as soon as the environment exists, so the delete step can remove it even when
# a later request fails. The key is masked before it goes to GITHUB_ENV as PERMITIO_API_KEY.
#
# usage: ci-acc-environment-create.sh
# Reads PERMITIO_PROJECT_API_KEY (a project-level key), RUN_ID, RUN_ATTEMPT, GITHUB_ENV and
# PERMITIO_API_URL (default https://api.permit.io). The environment's key is
# tf-acc-<RUN_ID>-<RUN_ATTEMPT>.
# Exit codes: 0 created, 1 the API refused a request, sent no key, or sent an ID or a key that
# is not one line, 2 the inputs are wrong,
# or the key is not a project-level key. The create call answers 200 on the live API; any
# 2xx counts as created.
set -euo pipefail

# GITHUB_ENV reads one NAME=value per line, so a value with a line break would export more.
single_line() {
  if [[ -z $2 || $2 == *$'\n'* || $2 == *$'\r'* ]]; then
    echo "::error title=Acceptance environment::The API's answer has no single-line $1." >&2
    exit 1
  fi
}

base=${PERMITIO_API_URL:-https://api.permit.io}
for name in PERMITIO_PROJECT_API_KEY RUN_ID RUN_ATTEMPT GITHUB_ENV; do
  if [[ -z ${!name:-} ]]; then
    echo "::error title=Acceptance environment::${name} is not set." >&2
    exit 2
  fi
done
for name in RUN_ID RUN_ATTEMPT; do
  if [[ ! ${!name} =~ ^[0-9]+$ ]]; then
    echo "::error title=Acceptance environment::${name} must be a number, not '${!name}'." >&2
    exit 2
  fi
done

status=0
response=$(curl -sS -w '\n%{http_code}' \
  --config <(printf 'header = "Authorization: Bearer %s"\n' "$PERMITIO_PROJECT_API_KEY") \
  "$base/v2/api-key/scope") || status=$?
code=${response##*$'\n'}
if ((status != 0)) || [[ $code != 200 ]]; then
  echo "::error title=Acceptance environment::Reading the scope of PERMITIO_PROJECT_API_KEY" \
    "failed with HTTP ${code:-none}." >&2
  exit 1
fi
scope=${response%$'\n'*}
project_id=$(jq -r '.project_id // ""' <<<"$scope") || {
  echo "::error title=Acceptance environment::The API's answer for the scope of" \
    "PERMITIO_PROJECT_API_KEY is not JSON." >&2
  exit 1
}
environment_id=$(jq -r '.environment_id // ""' <<<"$scope")
if [[ -z $project_id ]]; then
  echo "::error title=Acceptance environment::PERMITIO_PROJECT_API_KEY is not a project-level" \
    "key: the API's answer for its scope names no project." >&2
  exit 2
fi
if [[ -n $environment_id ]]; then
  echo "::error title=Acceptance environment::PERMITIO_PROJECT_API_KEY is an environment-level" \
    "key. It must be a project-level key." >&2
  exit 2
fi

key="tf-acc-${RUN_ID}-${RUN_ATTEMPT}"
body=$(jq -n --arg key "$key" '{key: $key, name: $key}')
status=0
response=$(curl -sS -X POST -H 'Content-Type: application/json' --data "$body" \
  -w '\n%{http_code}' \
  --config <(printf 'header = "Authorization: Bearer %s"\n' "$PERMITIO_PROJECT_API_KEY") \
  "$base/v2/projects/$project_id/envs") || status=$?
code=${response##*$'\n'}
if ((status != 0)) || [[ $code != 2?? ]]; then
  echo "::error title=Acceptance environment::Creating environment $key failed with" \
    "HTTP ${code:-none}." >&2
  exit 1
fi
env_id=$(jq -er '.id' <<<"${response%$'\n'*}") || {
  echo "::error title=Acceptance environment::The API's answer to creating $key has no ID." >&2
  exit 1
}
single_line "project ID" "$project_id"
single_line "environment ID" "$env_id"
{
  printf 'TF_ACC_PROJECT_ID=%s\n' "$project_id"
  printf 'TF_ACC_ENVIRONMENT_ID=%s\n' "$env_id"
} >>"$GITHUB_ENV"

status=0
response=$(curl -sS -w '\n%{http_code}' \
  --config <(printf 'header = "Authorization: Bearer %s"\n' "$PERMITIO_PROJECT_API_KEY") \
  "$base/v2/api-key/$project_id/$env_id") || status=$?
code=${response##*$'\n'}
if ((status != 0)) || [[ $code != 200 ]]; then
  echo "::error title=Acceptance environment::Reading the key of environment $key failed" \
    "with HTTP ${code:-none}." >&2
  exit 1
fi
key_body=${response%$'\n'*}
secret=$(jq -er '.secret | select(type == "string" and . != "")' <<<"$key_body") || {
  echo "::error title=Acceptance environment::The API's answer for the key of $key" \
    "has no secret." >&2
  exit 1
}

single_line "key" "$secret"
echo "::add-mask::${secret}"
printf 'PERMITIO_API_KEY=%s\n' "$secret" >>"$GITHUB_ENV"
echo "Created environment $key for the acceptance tests."
