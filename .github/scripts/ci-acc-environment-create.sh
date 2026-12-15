#!/usr/bin/env bash
# Creates the scratch environment of one acceptance run in the project of the CI key, then
# reads the environment's own API key. The environment's key and its project's ID go to
# GITHUB_ENV before the create request is sent, and its ID once the API's answer names it,
# so the delete step (scratchenv delete) can remove it, by ID or by key, even when the create
# request times out after the API made it or a later request fails. The environment's API key
# is masked before it goes to GITHUB_ENV as PERMITIO_API_KEY.
#
# usage: ci-acc-environment-create.sh
# Reads PERMITIO_PROJECT_API_KEY (a project-level key), RUN_ID, RUN_ATTEMPT, GITHUB_ENV and
# PERMITIO_API_URL (default https://api.permit.io). The environment's key is
# tf-acc-<RUN_ID>-<RUN_ATTEMPT>-test, the form scratch-env-sweep.yml looks for.
# Exit codes: 0 created, 1 the API refused a request, sent no key, or answered the create
# request without the environment's key or ID, or with an ID or a key that is not one line,
# 2 the inputs are wrong,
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
    hint=""
    if [[ $name == PERMITIO_PROJECT_API_KEY ]]; then
      hint=" CI sets it from the organization secret PERMITIO_SDK_CI_PROJECT_API_KEY, which"
      hint+=" this repository must be given access to."
    fi
    echo "::error title=Acceptance environment::${name} is not set.${hint}" >&2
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

key="tf-acc-${RUN_ID}-${RUN_ATTEMPT}-test"
single_line "project ID" "$project_id"
{
  printf 'TF_ACC_PROJECT_ID=%s\n' "$project_id"
  printf 'TF_ACC_ENVIRONMENT_KEY=%s\n' "$key"
} >>"$GITHUB_ENV"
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
# The ID counts only in an answer that names the environment this run asked for. $key is
# jq's, not the shell's.
# shellcheck disable=SC2016
created='select(.key == $key) | .id | select(type == "string" and . != "")'
env_id=$(jq -er --arg key "$key" "$created" <<<"${response%$'\n'*}") || {
  echo "::error title=Acceptance environment::The API's answer to creating $key does not" \
    "name it with an ID. The delete step deletes it by key." >&2
  exit 1
}
single_line "environment ID" "$env_id"
printf 'TF_ACC_ENVIRONMENT_ID=%s\n' "$env_id" >>"$GITHUB_ENV"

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
