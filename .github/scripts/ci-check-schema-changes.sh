#!/usr/bin/env bash
# Lists the provider schema changes a pull request makes, labelled BREAKING or
# non-breaking, in the job summary, and fails on a breaking change the pull request
# does not label. A breaking change passes with the breaking-change label, which takes
# triage access to add. The labels come from the event that started the run, and a
# re-run reuses that event: after adding the label, push again, or close and reopen the
# pull request. A base branch with no schema snapshot passes, except main: main must
# have one, since it is the branch the next release is compared with.
#
# usage: BASE_REF=<branch> REPO_URL=<git URL> SCHEMA=<path> SCHEMADIFF=<binary> \
#   LABELS=<JSON array> GITHUB_STEP_SUMMARY=<file> ci-check-schema-changes.sh
# REPO_URL is fetched without a token, so the base branch comes from a public URL.
# Exit codes: 0 no breaking change, or one the label allows; 1 a breaking change the
# label does not allow; 2 the schema could not be compared, or main has no snapshot.
set -euo pipefail

for name in BASE_REF REPO_URL SCHEMA SCHEMADIFF LABELS GITHUB_STEP_SUMMARY; do
  if [[ -z ${!name:-} ]]; then
    echo "::error title=Provider schema::${name} is not set." >&2
    exit 2
  fi
done

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

git fetch --no-tags --depth=1 "$REPO_URL" "$BASE_REF"
echo "### Provider schema changes against $BASE_REF" >>"$GITHUB_STEP_SUMMARY"
in_base=$(git ls-tree --name-only FETCH_HEAD -- "$SCHEMA")
if [[ -z $in_base ]]; then
  if [[ $BASE_REF == main ]]; then
    echo "::error title=Provider schema::main has no $SCHEMA to compare with." \
      "Commit the schema snapshot to main."
    echo "main has no $SCHEMA to compare with. Commit the schema snapshot to main." \
      >>"$GITHUB_STEP_SUMMARY"
    exit 2
  fi
  echo "no base schema: $BASE_REF has no $SCHEMA to compare with" |
    tee -a "$GITHUB_STEP_SUMMARY"
  exit 0
fi

git show "FETCH_HEAD:$SCHEMA" >"$tmp/base-schema.json"
status=0
"$SCHEMADIFF" "$tmp/base-schema.json" "$SCHEMA" >"$tmp/schemadiff.txt" || status=$?
cat "$tmp/schemadiff.txt"
{
  echo '```'
  cat "$tmp/schemadiff.txt"
  echo '```'
} >>"$GITHUB_STEP_SUMMARY"
case $status in
0) ;;
1)
  if ! allowed=$(jq 'any(.[]; . == "breaking-change")' <<<"$LABELS"); then
    echo "::error title=Breaking schema changes::Could not read the labels."
    exit 2
  fi
  if [[ $allowed != true ]]; then
    echo "::error title=Breaking schema changes::See the job summary. If they are" \
      "intended, add the breaking-change label, then push again or close and reopen" \
      "the pull request."
    exit 1
  fi
  echo "::warning title=Breaking schema changes::Allowed by the breaking-change label;" \
    "see the job summary."
  ;;
*) exit "$status" ;;
esac
