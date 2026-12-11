#!/usr/bin/env bash
# Installs the GoReleaser release that .tool-versions names, for linux x86_64, as
# DIR/goreleaser, and adds DIR to GITHUB_PATH when that is set. The archive must
# match GORELEASER_SHA256 below before it is unpacked, so a release asset replaced
# after it was pinned never runs.
#
# usage: install-goreleaser.sh DIR
#
# Run it from the repository root, which holds .tool-versions.
# Exit codes: 0 installed, 1 the archive does not match GORELEASER_SHA256, and 2 any
# other failure, such as a download, directory, unpacking or run that failed.
set -euo pipefail

failed() {
  local status=$?
  echo "::error title=Install GoReleaser::'${BASH_COMMAND}' failed with exit code" \
    "${status}, so GoReleaser is not installed."
  exit 2
}
trap failed ERR

# The SHA-256 of goreleaser_Linux_x86_64.tar.gz in the release that .tool-versions
# names. Change both together, by hand: Dependabot updates neither. Take the line from
# the release's checksums.txt after checking that file's signature, as GoReleaser's
# install guide shows, with the release's tag for VERSION:
#   cosign verify-blob --bundle checksums.txt.sigstore.json \
#     --certificate-identity \
#     'https://github.com/goreleaser/goreleaser/.github/workflows/release.yml@refs/tags/VERSION' \
#     --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
# and check the archive's build provenance:
#   gh attestation verify goreleaser_Linux_x86_64.tar.gz --repo goreleaser/goreleaser
readonly GORELEASER_SHA256=3b12cc7a097300fdb48ab71acb594a18050161a59be59fa63f688322bf082fe7
readonly ASSET=goreleaser_Linux_x86_64.tar.gz

if (($# != 1)); then
  echo "usage: $0 DIR" >&2
  exit 2
fi
dir=$1

version=$(awk '$1 == "goreleaser" { print $2 }' .tool-versions)
if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "::error title=Install GoReleaser::.tool-versions names no GoReleaser release" \
    "such as 'goreleaser 2.20.4'; found '${version}'."
  exit 2
fi

mkdir -p "$dir"
archive="$dir/$ASSET"
curl -fsSL --retry 3 --retry-connrefused -o "$archive" \
  "https://github.com/goreleaser/goreleaser/releases/download/v${version}/${ASSET}"
actual=$(sha256sum <"$archive" | cut -d ' ' -f 1)
if [[ $actual != "$GORELEASER_SHA256" ]]; then
  echo "::error title=Install GoReleaser::The ${ASSET} of GoReleaser ${version} has" \
    "SHA-256 ${actual}, not GORELEASER_SHA256 in $0. Change the two together."
  exit 1
fi
tar -xzf "$archive" -C "$dir" goreleaser
"$dir/goreleaser" --version
if [[ -n ${GITHUB_PATH:-} ]]; then
  echo "$dir" >>"$GITHUB_PATH"
fi
