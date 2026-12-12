#!/usr/bin/env bash
# Deletes the scratch environments that acceptance runs leave behind: the environments of
# the CI project whose key is tf-acc-<run ID>-<run attempt>, both numbers, as
# ci-acc-environment-create.sh names them, and that were created more than a day ago. The
# environments of other keys, other tf-acc- keys included, are never listed or deleted. DRY_RUN=1 lists them and
# deletes nothing. The environments are all read before the first delete, since a delete
# shifts the pages. A 404 on a delete counts as deleted; any other failed delete fails the
# script after the rest are deleted.
#
# usage: ci-acc-environment-sweep.sh
# Reads PERMITIO_PROJECT_API_KEY (a project-level key), DRY_RUN and PERMITIO_API_URL
# (default https://api.permit.io). The project is the one the key belongs to.
# Exit codes: 0 swept or nothing to sweep, 1 a request failed, a delete failed or a
# tf-acc- environment has an unreadable created_at, 2 the inputs are wrong or the key is
# not a project-level key.
set -euo pipefail

base=${PERMITIO_API_URL:-https://api.permit.io}
if [[ -z ${PERMITIO_PROJECT_API_KEY:-} ]]; then
  echo "::error title=Acceptance sweep::PERMITIO_PROJECT_API_KEY is not set." >&2
  exit 2
fi
case "${DRY_RUN:-}" in
"" | 0) dry_run=0 ;;
1) dry_run=1 ;;
*)
  echo "::error title=Acceptance sweep::DRY_RUN must be 1 or unset, not '${DRY_RUN}'." >&2
  exit 2
  ;;
esac

# The key reaches curl through a config file that bash writes with printf, so it is
# never in a process's arguments.
project_curl() {
  curl --config <(printf 'header = "Authorization: Bearer %s"\n' "$PERMITIO_PROJECT_API_KEY") "$@"
}

status=0
response=$(project_curl -sS -w '\n%{http_code}' "$base/v2/api-key/scope") || status=$?
code=${response##*$'\n'}
if ((status != 0)) || [[ $code != 200 ]]; then
  echo "::error title=Acceptance sweep::Reading the scope of PERMITIO_PROJECT_API_KEY failed" \
    "with HTTP ${code:-none}." >&2
  exit 1
fi
scope=${response%$'\n'*}
project_id=$(jq -r '.project_id // ""' <<<"$scope") || {
  echo "::error title=Acceptance sweep::The API's answer for the scope of" \
    "PERMITIO_PROJECT_API_KEY is not JSON." >&2
  exit 1
}
environment_id=$(jq -r '.environment_id // ""' <<<"$scope")
if [[ -z $project_id ]]; then
  echo "::error title=Acceptance sweep::PERMITIO_PROJECT_API_KEY is not a project-level key:" \
    "the API's answer for its scope names no project." >&2
  exit 2
fi
if [[ -n $environment_id ]]; then
  echo "::error title=Acceptance sweep::PERMITIO_PROJECT_API_KEY is an environment-level key." \
    "It must be a project-level key." >&2
  exit 2
fi

cutoff=$(($(date +%s) - 86400))
page_size=100
max_pages=1000
stale=$(mktemp)
trap 'rm -f "$stale"' EXIT

for ((page = 1; page <= max_pages; page++)); do
  status=0
  response=$(project_curl -sS -w '\n%{http_code}' \
    "$base/v2/projects/$project_id/envs?page=$page&per_page=$page_size") || status=$?
  code=${response##*$'\n'}
  if ((status != 0)) || [[ $code != 200 ]]; then
    echo "::error title=Acceptance sweep::Listing page $page of the environments failed with" \
      "HTTP ${code:-none}." >&2
    exit 1
  fi
  page_body=${response%$'\n'*}
  items=$(jq -c 'if type == "array" then . else error("not an array") end' <<<"$page_body") || {
    echo "::error title=Acceptance sweep::Page $page of the environments is not an array." >&2
    exit 1
  }
  if [[ $items == "[]" ]]; then
    break
  fi
  # created_at is an ISO 8601 timestamp: the API writes an offset such as +00:00, and the
  # offset may be any +HH:MM or -HH:MM, with or without fractional seconds. A missing zone is UTC.
  if ! matches=$(jq -r --argjson cutoff "$cutoff" '
    .[]
    | select((.key // "") | test("^tf-acc-[0-9]+-[0-9]+$"))
    | (.created_at | tostring
      | capture("^(?<base>[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(\\.[0-9]+)?"
        + "(?<zone>Z|(?<sign>[+-])(?<hh>[0-9]{2}):?(?<mm>[0-9]{2}))?$") // null) as $t
    | if $t == null then
        error("\(.key): created_at \(.created_at | tojson) is not an ISO 8601 timestamp")
      else . end
    | ((($t.hh // "0") | tonumber) * 3600 + (($t.mm // "0") | tonumber) * 60) as $offset
    | (($t.base + "Z" | fromdateiso8601)
        - (if $t.sign == "-" then -$offset else $offset end)) as $utc
    | select($utc < $cutoff)
    | "\(.id) \(.key)"
  ' <<<"$items"); then
    echo "::error title=Acceptance sweep::Page $page of the environments holds a tf-acc-" \
      "environment whose created_at is not an ISO 8601 timestamp. The message above names it." >&2
    exit 1
  fi
  if [[ -n $matches ]]; then
    printf '%s\n' "$matches" >>"$stale"
  fi
  if ((page == max_pages)); then
    echo "::error title=Acceptance sweep::The environments run past ${max_pages} pages." >&2
    exit 1
  fi
done

failed=0
count=0
while read -r env_id env_key; do
  count=$((count + 1))
  if ((dry_run)); then
    echo "Would delete environment ${env_key}."
    continue
  fi
  status=0
  code=$(project_curl -sS -o /dev/null -w '%{http_code}' -X DELETE \
    "$base/v2/projects/$project_id/envs/$env_id") || status=$?
  case "$code" in
  2?? | 404)
    echo "Deleted environment ${env_key}."
    ;;
  *)
    failed=$((failed + 1))
    echo "::error title=Acceptance sweep::Deleting environment ${env_key} failed with" \
      "curl exit ${status}, HTTP ${code:-none}." >&2
    ;;
  esac
done <"$stale"

if ((dry_run)); then
  echo "Dry run: ${count} tf-acc- environment(s) older than a day; none deleted."
  exit 0
fi
echo "Swept ${count} tf-acc- environment(s) older than a day, ${failed} not deleted."
((failed == 0))
