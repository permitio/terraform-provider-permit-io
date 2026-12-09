#!/usr/bin/env bash
# Installs one binary from a release archive. The archive must match SHA256 before it
# is unpacked, so an archive replaced after its checksum was pinned never runs.
#
# usage: report-install-tool.sh URL SHA256 BINARY DIR
# Installs DIR/BINARY, from the archive at URL, which must be a .tar.gz with BINARY at
# its top level.
# Exit codes: 0 installed, 1 the archive's SHA-256 is not SHA256, 2 any other failure,
# including the usage.
set -euo pipefail

if (($# != 4)); then
  echo "usage: $0 URL SHA256 BINARY DIR" >&2
  exit 2
fi
url=$1
expected=$2
binary=$3
dir=$4

if [[ ! $expected =~ ^[0-9a-f]{64}$ ]]; then
  echo "::error title=Install ${binary}::SHA256 must be 64 lowercase hex digits, not '${expected}'."
  exit 2
fi

mkdir -p "$dir"
archive="$dir/$(basename "$url")"
if ! curl -fsSL --retry 3 --retry-connrefused -o "$archive" "$url"; then
  echo "::error title=Install ${binary}::Could not download ${url}."
  exit 2
fi

if command -v sha256sum >/dev/null; then
  actual=$(sha256sum <"$archive" | cut -d ' ' -f 1)
else
  actual=$(shasum -a 256 <"$archive" | cut -d ' ' -f 1)
fi
if [[ $actual != "$expected" ]]; then
  echo "::error title=Install ${binary}::${url} has SHA-256 ${actual}, not ${expected}."
  exit 1
fi

if ! tar -xzf "$archive" -C "$dir" "$binary"; then
  echo "::error title=Install ${binary}::${binary} is not in ${url}."
  exit 2
fi
echo "Installed ${dir}/${binary}."
