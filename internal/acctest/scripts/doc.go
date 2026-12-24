// Package scripts tests the shell scripts that the scheduled and release workflows
// run to report their results: .github/scripts/report-*.sh and install-goreleaser.sh.
// Each test runs a script with fixtures and a fixed environment, and checks its exit
// code and what it writes. It also runs the last step of each workflow's notify job,
// which posts to Slack when the action that posts the messages did not start. The
// scripts need bash, jq, curl, openssl and gpg, as the
// runners have. The workflows run them on Linux, and the tests run on Linux and macOS:
// Windows cannot run a .sh file as a program.
package scripts
