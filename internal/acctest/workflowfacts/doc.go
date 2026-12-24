// Package workflowfacts checks that the GitHub workflows and their helper scripts agree:
// every script a workflow runs exists, and every script under .github/scripts has a Go
// test that runs it. A workflow that runs a script nothing tests, or a script that was
// renamed in one place only, fails here instead of on a runner.
// It also checks that Dependabot updates no package files in a directory where GitHub
// refuses its pull requests, and that the workflows post to Slack as slack_test.go says.
package workflowfacts
