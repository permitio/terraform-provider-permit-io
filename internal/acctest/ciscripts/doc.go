// Package ciscripts tests the shell scripts in .github/scripts that the workflows run.
// Each test runs a script on fixture files or fixture command output, so a change to
// the script fails here before a workflow runs it. The tests run on Linux, where CI
// has yq and bash.
package ciscripts
