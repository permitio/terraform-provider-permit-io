package workflowfacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// root is the repository root, relative to this package.
const root = "../../.."

// scriptRef matches a reference to a script under .github/scripts.
var scriptRef = regexp.MustCompile(`\.github/scripts/([A-Za-z0-9_.-]+\.sh)`)

// scripts returns the base names of the scripts under .github/scripts.
func scripts(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".github", "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sh") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// readFiles returns the content of every file under dir whose name ends in suffix,
// keyed by path.
func readFiles(t *testing.T, dir, suffix string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, suffix) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestEveryScriptHasAGoTestThatRunsIt(t *testing.T) {
	tests := readFiles(t, filepath.Join(root, "internal"), "_test.go")
	for _, name := range scripts(t) {
		found := false
		for _, content := range tests {
			if strings.Contains(content, name) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s has no Go test that runs it", name)
		}
	}
}

func TestEveryScriptAWorkflowRunsExists(t *testing.T) {
	present := map[string]bool{}
	for _, name := range scripts(t) {
		present[name] = true
	}
	for path, content := range readFiles(t, filepath.Join(root, ".github", "workflows"), ".yml") {
		for _, match := range scriptRef.FindAllStringSubmatch(content, -1) {
			if !present[match[1]] {
				t.Errorf("%s runs .github/scripts/%s, which does not exist", path, match[1])
			}
		}
	}
}

// workflowJobs is the part of a workflow file that TestEveryJobChecksOutBeforeItRunsAScript
// reads: each job's steps.
type workflowJobs struct {
	Jobs map[string]struct {
		Steps []struct {
			Uses string `yaml:"uses"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// A job starts on an empty runner, so a step that runs a script under .github/scripts
// fails with "No such file or directory" unless an earlier step checked out the repository.
func TestEveryJobChecksOutBeforeItRunsAScript(t *testing.T) {
	for path, content := range readFiles(t, filepath.Join(root, ".github", "workflows"), ".yml") {
		var workflow workflowJobs
		if err := yaml.Unmarshal([]byte(content), &workflow); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(workflow.Jobs) == 0 {
			t.Errorf("%s: no jobs read", path)
		}
		for name, job := range workflow.Jobs {
			checkedOut := false
			for i, step := range job.Steps {
				if strings.HasPrefix(step.Uses, "actions/checkout@") {
					checkedOut = true
				}
				if !checkedOut && scriptRef.MatchString(step.Run) {
					t.Errorf("%s: job %s runs a script in step %d before any checkout",
						path, name, i+1)
				}
			}
		}
	}
}

// reportedWorkflow is the part of a workflow file that the Slack tests read: the
// secrets a call declares, and each job's permissions and steps.
type reportedWorkflow struct {
	On struct {
		WorkflowCall struct {
			Secrets map[string]struct {
				Required bool `yaml:"required"`
			} `yaml:"secrets"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
	Jobs map[string]struct {
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			If  string `yaml:"if"`
			Run string `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// loadReportedWorkflow reads the workflow file at path.
func loadReportedWorkflow(t *testing.T, path string) reportedWorkflow {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var workflow reportedWorkflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return workflow
}

// A failed CI run on a push to main is reported to Slack, and on no other run, since a
// pull request's failure is already on the pull request and a release's on its tag.
func TestCIReportsAFailedPushToMainOnly(t *testing.T) {
	workflow := loadReportedWorkflow(t, filepath.Join(root, ".github", "workflows", "checks.yml"))
	if _, ok := workflow.On.WorkflowCall.Secrets["SLACK_WEBHOOK_URL"]; !ok {
		t.Error("checks.yml does not declare the SLACK_WEBHOOK_URL secret for its call")
	}
	if workflow.On.WorkflowCall.Secrets["SLACK_WEBHOOK_URL"].Required {
		t.Error("SLACK_WEBHOOK_URL is required by checks.yml's call, which a release " +
			"makes without it")
	}
	reportSteps := 0
	for _, step := range workflow.Jobs["aggregate"].Steps {
		if !strings.Contains(step.Run, "report-ci-failure.sh") &&
			!strings.Contains(step.Run, "report-post-slack.sh") {
			continue
		}
		reportSteps++
		for _, want := range []string{
			"failure()", "!cancelled()", "github.event_name == 'push'", "github.ref == 'refs/heads/main'",
		} {
			if !strings.Contains(step.If, want) {
				t.Errorf("step %q runs without %q in its condition", step.Run, want)
			}
		}
	}
	if reportSteps != 2 {
		t.Errorf("the aggregate job has %d Slack report steps, want 2", reportSteps)
	}
}

// The weekly security digest reads the open Dependabot and code scanning alerts, and the
// latest secret scan run, so the job that runs the alert script needs the permission for
// each. The twice-weekly vulnerability scan reports none of them and grants neither alert
// scope, so the alert counts reach Slack once a week.
func TestSecurityDigestReadsTheAlertsItReports(t *testing.T) {
	workflows := filepath.Join(root, ".github", "workflows")
	runners := 0
	for path := range readFiles(t, workflows, ".yml") {
		for name, job := range loadReportedWorkflow(t, path).Jobs {
			runsAlerts := false
			for _, step := range job.Steps {
				if strings.Contains(step.Run, "report-security-alerts.sh") {
					runsAlerts = true
				}
			}
			if !runsAlerts {
				continue
			}
			runners++
			if filepath.Base(path) != "security-digest.yml" {
				t.Errorf("%s: job %s runs report-security-alerts.sh; only the digest does",
					path, name)
			}
			for scope, want := range map[string]string{
				"vulnerability-alerts": "read",
				"security-events":      "read",
				"actions":              "read",
			} {
				if got := job.Permissions[scope]; got != want {
					t.Errorf("%s: job %s has %s: %q, want %q", path, name, scope, got, want)
				}
			}
		}
	}
	if runners != 1 {
		t.Errorf("%d jobs run report-security-alerts.sh, want 1", runners)
	}
	scan := loadReportedWorkflow(t, filepath.Join(workflows, "vuln-weekly.yml"))
	for name, job := range scan.Jobs {
		for _, scope := range []string{"vulnerability-alerts", "security-events"} {
			if got, ok := job.Permissions[scope]; ok {
				t.Errorf("vuln-weekly.yml: job %s grants %s: %q, which it does not use",
					name, scope, got)
			}
		}
	}
}
