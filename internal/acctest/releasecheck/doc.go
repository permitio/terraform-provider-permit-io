// Package releasecheck tests .github/scripts/check-release-artifacts.sh, which
// decides whether the release workflow publishes a build. The script runs on the
// Linux runners that make releases and needs GNU coreutils, so its test runs on
// Linux only.
package releasecheck
