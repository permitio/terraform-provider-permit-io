#!/usr/bin/env bash
# Downloads one Terraform release and unpacks it into DIR, which then holds the
# terraform executable. The zip must match SHA256 before it is unpacked, so a
# release file replaced after it was pinned never runs. This script is the one
# place that names HashiCorp's releases host; every workflow that installs
# Terraform calls it.
#
# usage: ci-install-terraform.sh VERSION PLATFORM SHA256 DIR
#   VERSION   an exact release, such as 1.17.2
#   PLATFORM  the release's platform, such as linux_amd64, darwin_arm64 or windows_amd64
#   SHA256    the SHA-256 of the release's zip for PLATFORM
#   DIR       the directory to unpack into; created when it does not exist
#
# Exit codes: 0 installed, 1 the zip does not match SHA256, and 2 any other failure,
# such as a bad argument, a download or an unpacking that failed.
set -euo pipefail

readonly RELEASES=https://releases.hashicorp.com/terraform

failed() {
  local status=$?
  echo "::error title=Install Terraform::'${BASH_COMMAND}' failed with exit code" \
    "${status}, so Terraform is not installed."
  exit 2
}
trap failed ERR

if (($# != 4)); then
  echo "usage: $0 VERSION PLATFORM SHA256 DIR" >&2
  exit 2
fi
version=$1
platform=$2
sha256=$3
dir=$4

if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "::error title=Install Terraform::VERSION must be an exact release such as 1.17.2;" \
    "got '${version}'."
  exit 2
fi
if [[ ! $sha256 =~ ^[0-9a-f]{64}$ ]]; then
  echo "::error title=Install Terraform::SHA256 must be 64 lowercase hex digits."
  exit 2
fi

name="terraform_${version}_${platform}.zip"
mkdir -p "$dir"
zip="$dir/$name"
curl -fsSL --retry 3 --retry-connrefused -o "$zip" "${RELEASES}/${version}/${name}"
# macOS has no sha256sum by default, and shasum is present on every runner. Both read
# stdin: given a path with a backslash, as on Windows, sha256sum prefixes its hash with one.
if command -v sha256sum >/dev/null; then
  actual=$(sha256sum <"$zip" | cut -d ' ' -f 1)
else
  actual=$(shasum -a 256 <"$zip" | cut -d ' ' -f 1)
fi
if [[ $actual != "$sha256" ]]; then
  echo "::error title=Install Terraform::${name} has SHA-256 ${actual}, not ${sha256}."
  exit 1
fi
# Git for Windows stopped shipping unzip in 2.56.1.windows.2, so Windows runners unpack
# with the tar.exe in System32: it is bsdtar, which reads zip archives, while the GNU
# tar on Git Bash's PATH does not.
if [[ ${RUNNER_OS:-} == Windows ]]; then
  system32=$(cygpath -u -S)
  "$system32/tar.exe" -xf "$zip" -C "$dir"
else
  unzip -q "$zip" -d "$dir"
fi
