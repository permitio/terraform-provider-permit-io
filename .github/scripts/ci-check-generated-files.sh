#!/usr/bin/env bash
# Checks that go generate left the tree as committed, and that docs/ holds at least
# MIN_DOCS resource and data source pages, so a generator that wrote nothing does not pass.
#
# usage: MIN_DOCS=<count> ci-check-generated-files.sh
# Exit codes: 0 the files match the commit and the pages are enough; 1 the files differ;
# 2 MIN_DOCS is not a number, or too few doc pages were generated.
set -euo pipefail

if [[ ! ${MIN_DOCS:-} =~ ^[0-9]+$ ]]; then
  echo "::error title=go generate::MIN_DOCS is not a number: '${MIN_DOCS:-}'." >&2
  exit 2
fi

changes=$(git status --porcelain)
if [[ -n $changes ]]; then
  printf '%s\n' "$changes"
  git diff
  echo "::error title=go generate::Generated files differ from the commit." \
    "Run 'go generate ./...' and commit the result."
  exit 1
fi
shopt -s nullglob
docs=(docs/resources/*.md docs/data-sources/*.md)
if ((${#docs[@]} < MIN_DOCS)); then
  echo "::error title=go generate::${#docs[@]} doc pages, expected at least ${MIN_DOCS}."
  exit 2
fi
echo "Generated files match the commit; ${#docs[@]} doc pages."
