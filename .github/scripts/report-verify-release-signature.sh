#!/usr/bin/env bash
# Verifies the GPG signature of a release's checksums file, and that the key that made
# it is the release key: its primary key fingerprint is RELEASE_KEY_FINGERPRINT. The
# keys must already be imported, from the Terraform Registry's list for the permitio
# namespace, so a signature by any other key does not verify.
#
# usage: report-verify-release-signature.sh SUMS SIG
# Reads RELEASE_KEY_FINGERPRINT, the release key's fingerprint, without spaces.
# Exit codes: 0 the signature is good and the release key made it, 1 it is not (a
# bad or missing signature, or one by another key), 2 the usage or the environment is
# wrong.
set -euo pipefail

if (($# != 2)) || [[ ! -f $1 ]]; then
  echo "usage: $0 SUMS SIG, with SUMS the checksums file and SIG its signature" >&2
  exit 2
fi
if [[ ! ${RELEASE_KEY_FINGERPRINT:-} =~ ^[0-9A-F]{40}$ ]]; then
  echo "::error title=Release signature::RELEASE_KEY_FINGERPRINT is not a 40-digit" \
    "fingerprint: '${RELEASE_KEY_FINGERPRINT:-}'."
  exit 2
fi

sums=$1
sig=$2
if [[ ! -f $sig ]]; then
  echo "::error title=Release signature::${sig} is missing, so the checksums are not signed."
  exit 1
fi

# The status lines are gpg's machine-readable output: VALIDSIG names the key that
# made the signature in its third field, and the primary key's fingerprint in its
# last, which is the same when a primary key signs.
status=$(gpg --batch --status-fd 1 --verify "$sig" "$sums" 2>/dev/null) || status=
if ! awk -v fpr="$RELEASE_KEY_FINGERPRINT" '
  $1 == "[GNUPG:]" && $2 == "VALIDSIG" && ($3 == fpr || $NF == fpr) { found = 1 }
  END { exit !found }' <<<"$status"; then
  echo "::error title=Release signature::${sums} does not verify with the release key" \
    "${RELEASE_KEY_FINGERPRINT}. Treat this as an incident, not a finding."
  exit 1
fi
echo "Good signature on ${sums} from the release key ${RELEASE_KEY_FINGERPRINT}."
