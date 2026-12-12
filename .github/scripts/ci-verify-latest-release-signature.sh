#!/usr/bin/env bash
# Imports the release keys that the Terraform Registry lists for the permitio namespace,
# then verifies the signature of the latest release's checksums file with the release key.
# The result goes to the step output status, and the step itself succeeds, so the job can
# report it.
#
# usage: RUNNER_TEMP=<dir holding release/> RELEASE_KEY_FINGERPRINT=<fingerprint> \
#   GITHUB_OUTPUT=<file> ci-verify-latest-release-signature.sh
# Exit codes: 0 the check ran and status holds its result; 2 RUNNER_TEMP or GITHUB_OUTPUT
# is not set.
set -euo pipefail

for name in RUNNER_TEMP GITHUB_OUTPUT; do
  if [[ -z ${!name:-} ]]; then
    echo "::error title=Release signature::${name} is not set." >&2
    exit 2
  fi
done
script_dir=$(cd "$(dirname "$0")" && pwd)
status=0
if ! curl -fsSL 'https://registry.terraform.io/v2/gpg-keys?filter%5Bnamespace%5D=permitio' |
  jq -r '.data[].attributes["ascii-armor"]' | gpg --batch --import; then
  echo "::error title=Release signature::Could not import the release keys" \
    "from the Terraform Registry."
  status=2
else
  "$script_dir/report-verify-release-signature.sh" \
    "$RUNNER_TEMP"/release/*_SHA256SUMS "$RUNNER_TEMP"/release/*_SHA256SUMS.sig ||
    status=$?
fi
echo "status=$status" >>"$GITHUB_OUTPUT"
