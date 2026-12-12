package workflowfacts

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// triggers pins the events that start each workflow, by file name. A workflow that is
// not listed fails, so a new trigger is a deliberate change here.
var triggers = map[string][]string{
	"coverage.yml":           {"schedule", "workflow_dispatch"},
	"mutation.yml":           {"pull_request", "schedule", "workflow_dispatch"},
	"release.yml":            {"push"},
	"secret-scan-weekly.yml": {"schedule", "workflow_dispatch"},
	"security-digest.yml":    {"schedule", "workflow_dispatch"},
	"skill.yml":              {"workflow_call"},
	"test.yml":               {"pull_request", "push", "workflow_dispatch", "workflow_call"},
	"vuln-weekly.yml":        {"schedule", "workflow_dispatch"},
}

// maxShortRun is the most lines a run block can have before it must be a script under
// .github/scripts, or be listed in acceptedLongRuns.
const maxShortRun = 5

// acceptedLongRuns lists the run blocks longer than maxShortRun that stay inline, by
// "file job step name". Each is an install that downloads a tool, an acceptance or offline
// go test step, a step that checks the whole repository with one tool, or release logic
// with no script test yet (the tag, checksum and artifact steps of release.yml). Move a
// block into a script under .github/scripts with a Go test, then remove its entry here.
var acceptedLongRuns = map[string]bool{
	"coverage.yml drift Check the live spec":                                     true,
	"mutation.yml mutation Install Terraform":                                    true,
	"mutation.yml mutation Install gremlins":                                     true,
	"mutation.yml mutation Run the mutation tests":                               true,
	"release.yml tag Check that the tagged commit is on main":                    true,
	"release.yml scan Scan the binaries":                                         true,
	"release.yml artifacts Pass on the checked checksums":                        true,
	"release.yml attest Check the files against the checked checksums":           true,
	"test.yml build Scan for vulnerabilities":                                    true,
	"test.yml offline Install ${{ matrix.cli }} ${{ matrix.version }}":           true,
	"test.yml offline Run offline tests":                                         true,
	"test.yml prek Install prek":                                                 true,
	"test.yml prek Run hooks":                                                    true,
	"test.yml coverage Check the API coverage":                                   true,
	"test.yml goreleaser Check whether the release files or the Go code changed": true,
	"test.yml test Run tests with Terraform 1.0":                                 true,
	"test.yml test Run tests with Terraform 1.1":                                 true,
	"test.yml test Run tests with Terraform 1.2":                                 true,
	"test.yml test Run tests with Terraform 1.3":                                 true,
	"test.yml test Run tests with Terraform 1.4":                                 true,
	"vuln-weekly.yml scan Scan the source":                                       true,
	"vuln-weekly.yml scan Download the latest release":                           true,
	"vuln-weekly.yml scan Scan the latest release":                               true,
}

// pinnedWorkflow is the part of a workflow file the pins read.
type pinnedWorkflow struct {
	On          map[string]any     `yaml:"on"`
	Permissions *map[string]string `yaml:"permissions"`
	Jobs        map[string]struct {
		Uses           string            `yaml:"uses"`
		Needs          any               `yaml:"needs"`
		Permissions    map[string]string `yaml:"permissions"`
		TimeoutMinutes any               `yaml:"timeout-minutes"`
		RunsOn         any               `yaml:"runs-on"`
		Strategy       struct {
			Matrix map[string]any `yaml:"matrix"`
		} `yaml:"strategy"`
		Steps []struct {
			Name string `yaml:"name"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func parsePinnedWorkflow(t *testing.T, path, content string) pinnedWorkflow {
	t.Helper()
	var workflow pinnedWorkflow
	if err := yaml.Unmarshal([]byte(content), &workflow); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return workflow
}

// stringValues returns the strings in v, which is a string or a list of strings.
func stringValues(v any) []string {
	switch value := v.(type) {
	case string:
		return []string{value}
	case []any:
		var out []string
		for _, item := range value {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// matrixRunners returns the os values of a job's matrix: the os key, and the os of each
// include entry, which is how test.yml sets its runners.
func matrixRunners(matrix map[string]any) []string {
	runners := stringValues(matrix["os"])
	include, _ := matrix["include"].([]any)
	for _, entry := range include {
		if fields, ok := entry.(map[string]any); ok {
			runners = append(runners, stringValues(fields["os"])...)
		}
	}
	return runners
}

// pinProblems returns what content breaks for the file name: its triggers, which must be
// want, its top-level permissions, each job's timeout and runner. A job that calls a
// reusable workflow takes no timeout, so it is exempt from the timeout check.
func pinProblems(t *testing.T, name string, want []string, content string) []string {
	t.Helper()
	workflow := parsePinnedWorkflow(t, name, content)
	var problems []string
	got := slices.Sorted(maps.Keys(workflow.On))
	wantSorted := slices.Sorted(slices.Values(want))
	if !slices.Equal(got, wantSorted) {
		problems = append(problems, fmt.Sprintf(
			"%s is started by %v, pinned to %v", name, got, wantSorted))
	}
	switch {
	case workflow.Permissions == nil:
		problems = append(problems, name+" has no top-level permissions")
	case len(*workflow.Permissions) != 0:
		problems = append(problems, name+" grants top-level permissions; they must be {}")
	}
	for jobName, job := range workflow.Jobs {
		if job.Uses == "" && job.TimeoutMinutes == nil {
			problems = append(problems, fmt.Sprintf("%s: job %s has no timeout-minutes", name, jobName))
		}
		runners := append(stringValues(job.RunsOn), matrixRunners(job.Strategy.Matrix)...)
		for _, runner := range runners {
			if strings.HasSuffix(runner, "-latest") {
				problems = append(problems, fmt.Sprintf(
					"%s: job %s runs on %s; pin the version", name, jobName, runner))
			}
		}
	}
	slices.Sort(problems)
	return problems
}

// longRuns returns the keys of the run blocks in content longer than maxShortRun lines.
func longRuns(t *testing.T, name, content string) []string {
	t.Helper()
	workflow := parsePinnedWorkflow(t, name, content)
	var keys []string
	for jobName, job := range workflow.Jobs {
		for _, step := range job.Steps {
			lines := strings.Count(strings.TrimRight(step.Run, "\n"), "\n") + 1
			if step.Run != "" && lines > maxShortRun {
				keys = append(keys, fmt.Sprintf("%s %s %s", name, jobName, step.Name))
			}
		}
	}
	slices.Sort(keys)
	return keys
}

// ciNeedProblems returns the problems with the ci job of content: it must need every other
// job, since CI gates only the jobs it needs.
func ciNeedProblems(t *testing.T, name, content string) []string {
	t.Helper()
	workflow := parsePinnedWorkflow(t, name, content)
	ci, ok := workflow.Jobs["ci"]
	if !ok {
		return []string{name + " has no ci job"}
	}
	var others []string
	for jobName := range workflow.Jobs {
		if jobName != "ci" {
			others = append(others, jobName)
		}
	}
	slices.Sort(others)
	if len(others) == 0 {
		return []string{name + " has no job besides ci"}
	}
	needs := stringValues(ci.Needs)
	slices.Sort(needs)
	if !slices.Equal(needs, others) {
		return []string{fmt.Sprintf("%s: ci needs %v, must need every other job %v", name, needs, others)}
	}
	return nil
}

// rank orders the permission levels a job can ask for, so the highest one is kept.
var rank = map[string]int{"none": 0, "read": 1, "write": 2}

// grantProblems returns the permissions that the tests job of release, which calls test.yml,
// does not grant for the permissions test.yml asks for. GitHub refuses the whole release run
// when a called job asks for a permission its caller does not grant.
func grantProblems(t *testing.T, workflowContent, releaseContent string) []string {
	t.Helper()
	workflow := parsePinnedWorkflow(t, "test.yml", workflowContent)
	release := parsePinnedWorkflow(t, "release.yml", releaseContent)
	tests := release.Jobs["tests"]
	if tests.Uses != "./.github/workflows/test.yml" {
		return []string{"release.yml tests job does not call ./.github/workflows/test.yml"}
	}
	asked := map[string]string{}
	add := func(perms map[string]string) {
		for scope, level := range perms {
			if rank[level] > rank[asked[scope]] {
				asked[scope] = level
			}
		}
	}
	if workflow.Permissions != nil {
		add(*workflow.Permissions)
	}
	for _, job := range workflow.Jobs {
		add(job.Permissions)
	}
	var problems []string
	for scope, level := range asked {
		granted := tests.Permissions[scope]
		if rank[level] > rank[granted] {
			problems = append(problems, fmt.Sprintf(
				"release.yml tests job must grant %s: %s, it grants %q", scope, level, granted))
		}
	}
	slices.Sort(problems)
	return problems
}

// workflowFiles returns the content of each workflow under .github/workflows, keyed by
// file name.
func workflowFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for path, content := range readFiles(t, filepath.Join(root, ".github", "workflows"), ".yml") {
		files[filepath.Base(path)] = content
	}
	return files
}

func TestEveryWorkflowIsPinned(t *testing.T) {
	files := workflowFiles(t)
	for name := range triggers {
		if _, ok := files[name]; !ok {
			t.Errorf("triggers pins %s, which does not exist", name)
		}
	}
	for name, content := range files {
		want, ok := triggers[name]
		if !ok {
			t.Errorf("%s is not pinned in triggers", name)
			continue
		}
		for _, problem := range pinProblems(t, name, want, content) {
			t.Error(problem)
		}
	}
}

func TestWorkflowsUseTheYMLExtension(t *testing.T) {
	for path := range readFiles(t, filepath.Join(root, ".github", "workflows"), ".yaml") {
		t.Errorf("%s uses .yaml; the pins read only .yml workflows, so rename it", path)
	}
}

func TestCIJobNeedsEveryOtherJob(t *testing.T) {
	workflow := readRepoFile(t, ".github/workflows/test.yml")
	for _, problem := range ciNeedProblems(t, "test.yml", workflow) {
		t.Error(problem)
	}
}

func TestReleaseTestsGrantWhatTestYMLAsks(t *testing.T) {
	workflow := readRepoFile(t, ".github/workflows/test.yml")
	release := readRepoFile(t, ".github/workflows/release.yml")
	for _, problem := range grantProblems(t, workflow, release) {
		t.Error(problem)
	}
}

func TestLongRunBlocksAreMovedToScriptsOrAccepted(t *testing.T) {
	seen := map[string]bool{}
	for name, content := range workflowFiles(t) {
		for _, key := range longRuns(t, name, content) {
			seen[key] = true
			if !acceptedLongRuns[key] {
				t.Errorf("run block %q is longer than %d lines: move it to a script under "+
					".github/scripts with a Go test, or accept it in acceptedLongRuns",
					key, maxShortRun)
			}
		}
	}
	for key := range acceptedLongRuns {
		if !seen[key] {
			t.Errorf("acceptedLongRuns lists %q, which is not a run block longer than %d lines",
				key, maxShortRun)
		}
	}
}

func TestPinProblemsPlanted(t *testing.T) {
	const pinned = "on: {push: null}\npermissions: {}\n"
	cases := map[string]struct {
		content string
		want    string
	}{
		"clean fixture": {
			content: pinned + "jobs:\n  build:\n" +
				"    runs-on: ubuntu-24.04\n    timeout-minutes: 5\n    steps: []\n",
		},
		"reusable call without a timeout is allowed": {
			content: pinned + "jobs:\n  call:\n    uses: ./other.yml\n",
		},
		"trigger that is not pinned": {
			content: "on: {pull_request: null}\npermissions: {}\n" +
				"jobs:\n  b:\n    timeout-minutes: 5\n    runs-on: ubuntu-24.04\n",
			want: "is started by [pull_request], pinned to [push]",
		},
		"no top-level permissions": {
			content: "on: {push: null}\njobs:\n  b:\n    timeout-minutes: 5\n    runs-on: ubuntu-24.04\n",
			want:    "has no top-level permissions",
		},
		"top-level permissions granted": {
			content: "on: {push: null}\npermissions: {contents: read}\n" +
				"jobs:\n  b:\n    timeout-minutes: 5\n    runs-on: ubuntu-24.04\n",
			want: "grants top-level permissions",
		},
		"job without a timeout": {
			content: pinned + "jobs:\n  build:\n    runs-on: ubuntu-24.04\n",
			want:    "job build has no timeout-minutes",
		},
		"runner on a latest image": {
			content: pinned + "jobs:\n  build:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n",
			want:    "runs on ubuntu-latest; pin the version",
		},
		"matrix runner on a latest image": {
			content: pinned + "jobs:\n  build:\n    timeout-minutes: 5\n    runs-on: ${{ matrix.os }}\n" +
				"    strategy:\n      matrix:\n        os: [macos-26, windows-latest]\n",
			want: "runs on windows-latest; pin the version",
		},
		"matrix include runner on a latest image": {
			content: pinned + "jobs:\n  build:\n    timeout-minutes: 5\n    runs-on: ${{ matrix.os }}\n" +
				"    strategy:\n      matrix:\n        include:\n          - os: windows-latest\n",
			want: "runs on windows-latest; pin the version",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			problems := pinProblems(t, "fixture.yml", []string{"push"}, tc.content)
			checkPlanted(t, problems, tc.want)
		})
	}
}

func TestCINeedsAndGrantsPlanted(t *testing.T) {
	const twoJobs = "jobs:\n  build:\n    runs-on: ubuntu-24.04\n  ci:\n    needs: [build]\n"
	cases := map[string]struct {
		workflow string
		want     string
	}{
		"ci needs every other job": {workflow: twoJobs},
		"ci leaves a job out": {
			workflow: "jobs:\n  build:\n    runs-on: ubuntu-24.04\n  lint:\n" +
				"    runs-on: ubuntu-24.04\n  ci:\n    needs: [build]\n",
			want: "ci needs [build], must need every other job [build lint]",
		},
		"no ci job": {
			workflow: "jobs:\n  build:\n    runs-on: ubuntu-24.04\n",
			want:     "has no ci job",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			problems := ciNeedProblems(t, "fixture.yml", tc.workflow)
			checkPlanted(t, problems, tc.want)
		})
	}
}

func TestGrantsPlanted(t *testing.T) {
	const testYML = "permissions: {}\njobs:\n  build:\n    permissions: {contents: write}\n"
	const calls = "jobs:\n  tests:\n    uses: ./.github/workflows/test.yml\n"
	cases := map[string]struct {
		release string
		want    string
	}{
		"grants what is asked": {
			release: calls + "    permissions: {contents: write}\n",
		},
		"grants less than is asked": {
			release: calls + "    permissions: {contents: read}\n",
			want:    "release.yml tests job must grant contents: write, it grants \"read\"",
		},
		"does not call test.yml": {
			release: "jobs:\n  tests:\n    uses: ./other.yml\n",
			want:    "does not call ./.github/workflows/test.yml",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			problems := grantProblems(t, testYML, tc.release)
			checkPlanted(t, problems, tc.want)
		})
	}
}

// checkPlanted fails unless problems holds none when want is empty, or one that contains want.
func checkPlanted(t *testing.T, problems []string, want string) {
	t.Helper()
	if want == "" {
		if len(problems) != 0 {
			t.Fatalf("problems %v, want none", problems)
		}
		return
	}
	if !containsProblem(problems, want) {
		t.Fatalf("problems %v, want one containing %q", problems, want)
	}
}

func TestLongRunsPlanted(t *testing.T) {
	shortRun := `      - name: Short step
        run: |
          a
          b
          c
          d
          e
`
	longRun := `      - name: Long step
        run: |
          a
          b
          c
          d
          e
          f
`
	content := "jobs:\n  build:\n    steps:\n" + shortRun + longRun
	got := longRuns(t, "fixture.yml", content)
	want := []string{"fixture.yml build Long step"}
	if !slices.Equal(got, want) {
		t.Fatalf("long runs %v, want %v", got, want)
	}
}

// readRepoFile returns the content of the file at path, relative to the repository root.
func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func containsProblem(problems []string, want string) bool {
	for _, problem := range problems {
		if strings.Contains(problem, want) {
			return true
		}
	}
	return false
}
