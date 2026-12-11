//go:build linux

package ciscripts

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// The workflow checks read the workflow files the prek job names, so each test runs a
// check on a fixture workflow, and TestWorkflowChecksPassOnRepository runs them on the
// repository's own workflows.

const ciNeedsScript = "ci-check-ci-needs.sh"

func TestCheckCINeedsEveryOtherJob(t *testing.T) {
	cases := map[string]struct {
		workflow   string
		wantCode   int
		wantOutput string
	}{
		"every job is needed": {
			workflow: `jobs:
  build: {runs-on: ubuntu-24.04}
  lint: {runs-on: ubuntu-24.04}
  ci: {needs: [build, lint]}
`,
			wantCode:   0,
			wantOutput: "CI needs every other job: build, lint.",
		},
		"a job is left out": {
			workflow: `jobs:
  build: {runs-on: ubuntu-24.04}
  lint: {runs-on: ubuntu-24.04}
  ci: {needs: [build]}
`,
			wantCode:   1,
			wantOutput: "must list every other job",
		},
		"no job besides CI": {
			workflow: `jobs:
  ci: {needs: []}
`,
			wantCode:   2,
			wantOutput: "No jobs read",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"w.yml": tc.workflow})
			got := runScript(t, dir, ciNeedsScript, []string{"WORKFLOW=w.yml"})
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

const releaseGrantsScript = "ci-check-release-grants.sh"

// releaseFixture calls the workflow w.yml from its tests job, which grants grant.
func releaseFixture(grant string) string {
	return `jobs:
  tests:
    uses: ./w.yml
    permissions:
      contents: ` + grant + `
`
}

func TestCheckReleaseGrantsEveryPermission(t *testing.T) {
	workflow := `permissions: {}
jobs:
  build:
    permissions:
      contents: write
`
	cases := map[string]struct {
		release    string
		wantCode   int
		wantOutput string
	}{
		"the release grants the permission": {
			release:    releaseFixture("write"),
			wantCode:   0,
			wantOutput: "grants every permission",
		},
		"the release grants less": {
			release:    releaseFixture("read"),
			wantCode:   1,
			wantOutput: "must grant contents: write",
		},
		"the release does not call the workflow": {
			release:    "jobs:\n  tests:\n    uses: ./other.yml\n",
			wantCode:   2,
			wantOutput: "does not call w.yml",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"w.yml": workflow, "release.yml": tc.release})
			got := runScript(t, dir, releaseGrantsScript,
				[]string{"WORKFLOW=w.yml", "RELEASE=release.yml"})
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

const terraformLegsScript = "ci-check-terraform-legs.sh"

// legsFixture is an offline job with one leg per version, on linux_amd64.
func legsFixture(legs ...string) string {
	out := "jobs:\n  offline:\n    strategy:\n      matrix:\n        include:\n"
	for _, leg := range legs {
		out += "          - cli: terraform\n            version: " + leg + "\n" +
			"            platform: linux_amd64\n            sha256: " + sha256For(leg) + "\n"
	}
	return out
}

// sha256For is a fake checksum per version, so a test can name the pinned one.
func sha256For(version string) string {
	switch version {
	case "1.5.7":
		return "1111111111111111111111111111111111111111111111111111111111111111"
	case "1.17.2":
		return "2222222222222222222222222222222222222222222222222222222222222222"
	default:
		return "3333333333333333333333333333333333333333333333333333333333333333"
	}
}

const pinnedSHA256 = "2222222222222222222222222222222222222222222222222222222222222222"

func TestCheckTerraformLegsRunTheFloorAndThePin(t *testing.T) {
	env := []string{"WORKFLOW=w.yml", "TERRAFORM_VERSION=1.17.2", "TERRAFORM_SHA256=" + pinnedSHA256}
	cases := map[string]struct {
		workflow   string
		env        []string
		wantCode   int
		wantOutput string
	}{
		"the floor and the pin": {
			workflow:   legsFixture("1.5.7", "1.17.2"),
			env:        env,
			wantCode:   0,
			wantOutput: "The Terraform legs run 1.5.7 and 1.17.2.",
		},
		"a third version": {
			workflow:   legsFixture("1.5.7", "1.16.0", "1.17.2"),
			env:        env,
			wantCode:   1,
			wantOutput: "expected the floor and 1.17.2",
		},
		"the pinned checksum is wrong": {
			workflow: legsFixture("1.5.7", "1.17.2"),
			env: []string{"WORKFLOW=w.yml", "TERRAFORM_VERSION=1.17.2",
				"TERRAFORM_SHA256=" + sha256For("1.5.7")},
			wantCode:   1,
			wantOutput: "expected TERRAFORM_SHA256",
		},
		"no Terraform leg": {
			workflow:   "jobs:\n  offline:\n    strategy:\n      matrix:\n        include: []\n",
			env:        env,
			wantCode:   2,
			wantOutput: "No Terraform legs read",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"w.yml": tc.workflow})
			got := runScript(t, dir, terraformLegsScript, tc.env)
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

const declaredVersionsScript = "ci-check-declared-versions.sh"

// declaredLegs is the offline job of the repository: Terraform 1.5.7 to 1.17 and
// OpenTofu 1.11 to 1.13, as the docs must declare.
const declaredLegs = `jobs:
  offline:
    strategy:
      matrix:
        include:
          - cli: terraform
            version: 1.5.7
          - cli: terraform
            version: 1.17.2
          - cli: tofu
            version: 1.11.14
          - cli: tofu
            version: 1.13.11
`

func TestCheckDeclaredVersionsMatchTheLegs(t *testing.T) {
	cases := map[string]struct {
		readme     string
		wantCode   int
		wantOutput string
	}{
		"the README declares both ranges": {
			readme:     "Terraform 1.5.7 through 1.17 and OpenTofu 1.11 through 1.13.\n",
			wantCode:   0,
			wantOutput: "Every file declares Terraform 1.5.7 through 1.17",
		},
		"the README declares a wrong floor": {
			readme:     "Terraform 1.4 through 1.17 and OpenTofu 1.11 through 1.13.\n",
			wantCode:   1,
			wantOutput: `lacks "1.5.7 through 1.17"`,
		},
		"the README declares an open range": {
			readme:     "Terraform 1.5.7 through 1.17 and OpenTofu 1.11 through 1.13, and OpenTofu 1.14 or later.\n",
			wantCode:   1,
			wantOutput: `declares "OpenTofu 1.14 or later"`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"w.yml": declaredLegs, "README.md": tc.readme})
			got := runScript(t, dir, declaredVersionsScript,
				[]string{"WORKFLOW=w.yml", "DECLARING=README.md"})
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

func TestCheckDeclaredVersionsNeedsTheLegs(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"w.yml": "jobs: {}\n", "README.md": "Terraform 1.5.7\n"})
	got := runScript(t, dir, declaredVersionsScript,
		[]string{"WORKFLOW=w.yml", "DECLARING=README.md"})
	wantResult(t, got, 2, "No Terraform or OpenTofu legs read")
}

const testStepScript = "ci-check-test-step.sh"

// stepsJSON is the toJSON(steps) of a job whose steps have the given outcomes.
func stepsJSON(t *testing.T, outcomes map[string]string) string {
	t.Helper()
	steps := map[string]map[string]string{}
	for id, outcome := range outcomes {
		steps[id] = map[string]string{"outcome": outcome}
	}
	data, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCheckTestStepRunsExactlyOne(t *testing.T) {
	cases := map[string]struct {
		steps      string
		wantCode   int
		wantOutput string
	}{
		"one test step ran": {
			steps: stepsJSON(t, map[string]string{
				"tests-1-0": "success", "setup": "success", "tests-1-1": "skipped",
			}),
			wantCode:   0,
			wantOutput: "ran its tests in step tests-1-0",
		},
		"no test step ran": {
			steps: stepsJSON(t, map[string]string{
				"tests-1-0": "skipped", "setup": "success",
			}),
			wantCode:   2,
			wantOutput: "No test step ran for Terraform 1.0.*",
		},
		"two test steps ran": {
			steps: stepsJSON(t, map[string]string{
				"tests-1-0": "success", "tests-1-1": "success",
			}),
			wantCode:   1,
			wantOutput: "give each label one step",
		},
		"the steps are not JSON": {
			steps:      "{",
			wantCode:   2,
			wantOutput: "Could not read the step outcomes",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := runScript(t, t.TempDir(), testStepScript,
				[]string{"LABEL=1.0.*", "STEPS=" + tc.steps})
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

const neededJobsScript = "ci-check-needed-jobs.sh"

// neededJobs is the toJSON(needs) of CI, with each job's result.
func neededJobs(t *testing.T, results map[string]string) string {
	t.Helper()
	needs := map[string]map[string]string{}
	for job, result := range results {
		needs[job] = map[string]string{"result": result}
	}
	data, err := json.Marshal(needs)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// allJobsSucceeded is the ten jobs CI needs, each successful.
func allJobsSucceeded() map[string]string {
	results := map[string]string{}
	for _, job := range []string{"build", "coverage", "dependency-review", "generate",
		"goreleaser", "offline", "prek", "secrets", "skill", "test"} {
		results[job] = "success"
	}
	return results
}

func TestCheckNeededJobsSucceeded(t *testing.T) {
	withSkippedReview := allJobsSucceeded()
	withSkippedReview["dependency-review"] = "skipped"
	withFailure := allJobsSucceeded()
	withFailure["offline"] = "failure"
	cases := map[string]struct {
		needs      string
		event      string
		expected   string
		wantCode   int
		wantOutput string
	}{
		"every job succeeded": {
			needs: neededJobs(t, allJobsSucceeded()), event: "pull_request", expected: "10",
			wantCode: 0,
		},
		"a job failed on a pull request": {
			needs: neededJobs(t, withFailure), event: "pull_request", expected: "10",
			wantCode: 1, wantOutput: "Jobs that did not succeed: offline failure",
		},
		"dependency review skipped on a push": {
			needs: neededJobs(t, withSkippedReview), event: "push", expected: "10",
			wantCode: 0,
		},
		"dependency review skipped on a pull request": {
			needs: neededJobs(t, withSkippedReview), event: "pull_request", expected: "10",
			wantCode: 1, wantOutput: "dependency-review skipped",
		},
		"a job result is missing": {
			needs: neededJobs(t, withFailure), event: "pull_request", expected: "11",
			wantCode: 2, wantOutput: "10 job results, expected 11",
		},
		"the needs are not JSON": {
			needs: "[", event: "push", expected: "10",
			wantCode: 2, wantOutput: "Could not read the job results",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := runScript(t, t.TempDir(), neededJobsScript, []string{
				"NEEDS=" + tc.needs, "EVENT=" + tc.event, "EXPECTED_JOBS=" + tc.expected,
			})
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

// TestWorkflowChecksPassOnRepository runs the workflow checks on the repository's own
// workflows, the files CI checks. A workflow change that breaks one of them fails here.
func TestWorkflowChecksPassOnRepository(t *testing.T) {
	root := repoRoot(t)
	testWorkflow := filepath.Join(".github", "workflows", "test.yml")
	releaseWorkflow := filepath.Join(".github", "workflows", "release.yml")
	wantResult(t, runScript(t, root, ciNeedsScript, []string{"WORKFLOW=" + testWorkflow}),
		0, "CI needs every other job")
	wantResult(t, runScript(t, root, releaseGrantsScript,
		[]string{"WORKFLOW=" + testWorkflow, "RELEASE=" + releaseWorkflow}),
		0, "grants every permission")
	wantResult(t, runScript(t, root, terraformLegsScript, []string{
		"WORKFLOW=" + testWorkflow, "TERRAFORM_VERSION=1.17.2",
		"TERRAFORM_SHA256=e6f16b2f0b137ee5729caa8c4e79a3bae4ee261acd198a1fcfa8584a6296605b",
	}), 0, "The Terraform legs run")
	wantResult(t, runScript(t, root, declaredVersionsScript, []string{
		"WORKFLOW=" + testWorkflow,
		"DECLARING=README.md templates/index.md.tmpl templates/guides/version-1-upgrade.md.tmpl " +
			"skills/terraform-provider-permit-io-1-migration/SKILL.md " +
			"skills/terraform-provider-permit-io-1-migration/references/changes.md",
	}), 0, "Every file declares")
}
