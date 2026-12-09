#!/usr/bin/env bash
# Unpacks the provider binary from each release archive into bin/NAME, where NAME is
# the archive's file name without .zip. The scans and the SBOM read the binaries there.
#
# usage: release-unpack-binaries.sh ZIP...
# Exit codes: 0 unpacked, 2 usage or an archive that does not hold the binary.
set -euo pipefail

if (($# == 0)); then
  echo "usage: $0 ZIP..." >&2
  exit 2
fi
for zip in "$@"; do
  dir="bin/$(basename "$zip" .zip)"
  mkdir -p "$dir"
  if ! unzip -q "$zip" 'terraform-provider-permit-io_v*' -d "$dir"; then
    echo "::error title=Unpack::${zip} does not hold terraform-provider-permit-io_v*." >&2
    exit 2
  fi
done
