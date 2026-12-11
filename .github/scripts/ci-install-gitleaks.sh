#!/usr/bin/env bash
# Installs the gitleaks release that .tool-versions names, for linux x86_64, as
# DIR/gitleaks, and adds DIR to GITHUB_PATH when that is set. The archive must
# match GITLEAKS_SHA256 below before it is unpacked, so a release asset replaced
# after it was pinned never runs.
#
# usage: ci-install-gitleaks.sh DIR
#
# Run it from the repository root, which holds .tool-versions.
# Exit codes: 0 installed, 1 the archive does not match GITLEAKS_SHA256, and 2 any
# other failure, such as a download, directory, unpacking or run that failed.
set -euo pipefail

failed() {
  local status=$?
  echo "::error title=Install gitleaks::'${BASH_COMMAND}' failed with exit code" \
    "${status}, so gitleaks is not installed."
  exit 2
}
trap failed ERR

# The SHA-256 of gitleaks_<version>_linux_x64.tar.gz in the release that
# .tool-versions names. Change both together, by hand: Dependabot updates neither.
# Take the line from the release's gitleaks_<version>_checksums.txt.
readonly GITLEAKS_SHA256=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb

if (($# != 1)); then
  echo "usage: $0 DIR" >&2
  exit 2
fi
dir=$1

version=$(awk '$1 == "gitleaks" { print $2 }' .tool-versions)
if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "::error title=Install gitleaks::.tool-versions names no gitleaks release" \
    "such as 'gitleaks 8.30.1'; found '${version}'."
  exit 2
fi

asset="gitleaks_${version}_linux_x64.tar.gz"
mkdir -p "$dir"
archive="$dir/$asset"
curl -fsSL --retry 3 --retry-connrefused -o "$archive" \
  "https://github.com/gitleaks/gitleaks/releases/download/v${version}/${asset}"
actual=$(sha256sum <"$archive" | cut -d ' ' -f 1)
if [[ $actual != "$GITLEAKS_SHA256" ]]; then
  echo "::error title=Install gitleaks::${asset} of gitleaks ${version} has SHA-256" \
    "${actual}, not GITLEAKS_SHA256 in $0. Change the two together."
  exit 1
fi
tar -xzf "$archive" -C "$dir" gitleaks
"$dir/gitleaks" version
if [[ -n ${GITHUB_PATH:-} ]]; then
  echo "$dir" >>"$GITHUB_PATH"
fi
