package workflowfacts

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The Slack rules of the repo standard (NOTIF-1 to NOTIF-6, CI-8), as the workflows must
// follow them: every message is built by a TypeScript script under .github/scripts
// (slack.ts) in a notify job, except the simple notices named here, and each notify job
// ends with the same bash fallback that posts that the run failed.

// slackSecrets are the only secrets a workflow may post to Slack with: the R&D channel's
// and the security channel's webhooks (NOTIF-6).
var slackSecrets = []string{
	"PERMITIO_RND_SLACK_WEBHOOK_URL",
	"PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
}

// simpleNotices are the Slack posts that are not built by a Slack script, by "file job
// step": one fixed sentence with trusted values only (NOTIF-2).
var simpleNotices = []string{"test.yml ci Post that the checks failed on main"}

// alwaysOutsideNotify lists, by "file job" or "file job step", where always() may stand
// outside a notify job (CI-8): the aggregate check, the cleanup steps, and the simple
// notices that report a failure or a cancel.
var alwaysOutsideNotify = []string{
	"test.yml ci",
	"test.yml ci Post that the checks failed on main",
	"checks.yml test Delete the project-key test's environment",
	"checks.yml test Delete the scratch environment",
}

const runFailedStep = "Post that the run failed"

// stepIf matches a notify job's step condition: always(), alone or before more.
var stepIf = regexp.MustCompile(`^\$\{\{ always\(\)(?: && .+)? \}\}$`)

var slackScript = regexp.MustCompile(`node \.github/scripts/[a-z0-9-]+-slack\.ts`)

// secretRef matches a read of a secret by name: secrets.NAME, or secrets[...], which
// readSecrets refuses.
var secretRef = regexp.MustCompile(`secrets(?:\.([A-Za-z0-9_]+)|\s*\[)`)

// inheritSecrets matches a reusable workflow call that passes every secret.
var inheritSecrets = regexp.MustCompile(`secrets:\s*inherit`)

// workflowSecrets are the only secrets the workflows read (the baseline's secrets list):
// organization secrets shared with this repository, the two Slack webhooks (NOTIF-6) and
// the acceptance tests' project-level Permit key; the tests' optional organization-level
// key, a repository secret; and the release key and its passphrase, secrets of the
// release environment. A secret not listed here is a typo or one the repository does not
// have, and one listed that nothing reads should be deleted.
var workflowSecrets = []string{
	"GPG_PRIVATE_KEY",
	"PASSPHRASE",
	"PERMITIO_ORG_API_KEY",
	"PERMITIO_RND_SLACK_WEBHOOK_URL",
	"PERMITIO_SDK_CI_PROJECT_API_KEY",
	"PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
}

// trustedExpressions are what a simple notice's env may hold besides its webhook: a job's
// result and the login that started the run, which can neither ping nor link (NOTIF-2).
var trustedExpressions = regexp.MustCompile(
	`^\$\{\{ (needs\.[a-z0-9_-]+\.result|github\.actor|github\.repository|github\.workflow) \}\}$`)

type slackStep struct {
	Name            string            `yaml:"name"`
	ID              string            `yaml:"id"`
	If              string            `yaml:"if"`
	Uses            string            `yaml:"uses"`
	Run             string            `yaml:"run"`
	Shell           string            `yaml:"shell"`
	ContinueOnError any               `yaml:"continue-on-error"`
	Env             map[string]string `yaml:"env"`
}

type slackJob struct {
	If              string      `yaml:"if"`
	ContinueOnError any         `yaml:"continue-on-error"`
	Steps           []slackStep `yaml:"steps"`
}

type slackWorkflow struct {
	Jobs map[string]slackJob `yaml:"jobs"`
}

// slackWorkflows reads every workflow, by base name.
func slackWorkflows(t *testing.T) map[string]slackWorkflow {
	t.Helper()
	workflows := map[string]slackWorkflow{}
	for path, content := range readFiles(t, filepath.Join(root, ".github", "workflows"), ".yml") {
		var workflow slackWorkflow
		if err := yaml.Unmarshal([]byte(content), &workflow); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		workflows[filepath.Base(path)] = workflow
	}
	return workflows
}

// sortedKeys returns the map's keys in order, so failures read the same each run.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// notifyJobs returns the notify jobs, by "file job".
func notifyJobs(t *testing.T) map[string]slackJob {
	t.Helper()
	jobs := map[string]slackJob{}
	for file, workflow := range slackWorkflows(t) {
		if job, ok := workflow.Jobs["notify"]; ok {
			jobs[file+" notify"] = job
		}
	}
	if len(jobs) == 0 {
		t.Fatal("no workflow has a notify job")
	}
	return jobs
}

func TestNoWorkflowPostsThroughASlackAction(t *testing.T) {
	for file, workflow := range slackWorkflows(t) {
		for name, job := range workflow.Jobs {
			for _, step := range job.Steps {
				if strings.Contains(strings.ToLower(step.Uses), "slack") {
					t.Errorf("%s %s uses %s; post through a script under .github/scripts",
						file, name, step.Uses)
				}
			}
		}
	}
}

func TestSlackScriptStepsFailTheJob(t *testing.T) {
	for file, workflow := range slackWorkflows(t) {
		for name, job := range workflow.Jobs {
			for _, step := range job.Steps {
				if slackScript.MatchString(step.Run) && step.ContinueOnError != nil {
					t.Errorf("%s %s %q sets continue-on-error; a post Slack refuses must "+
						"fail the step, so the fallback runs", file, name, step.Name)
				}
			}
		}
	}
}

func TestWorkflowsReadOnlyTheRepositorySecrets(t *testing.T) {
	read := map[string]bool{}
	files := readFiles(t, filepath.Join(root, ".github", "workflows"), ".yml")
	for _, path := range sortedKeys(files) {
		content := files[path]
		if inheritSecrets.MatchString(content) {
			t.Errorf("%s passes every secret to a called workflow; name the ones it needs", path)
		}
		for _, match := range secretRef.FindAllStringSubmatch(content, -1) {
			name := match[1]
			if name == "" {
				t.Errorf("%s reads a secret by index; read it as secrets.NAME", path)
				continue
			}
			read[name] = true
			if !slices.Contains(workflowSecrets, name) {
				t.Errorf("%s reads secrets.%s, which is not one of %v", path, name,
					workflowSecrets)
			}
		}
	}
	for _, name := range workflowSecrets {
		if !read[name] {
			t.Errorf("no workflow reads %s; delete the secret and its entry", name)
		}
	}
}

// Every step that reads a Slack secret is in a notify job, runs a Slack script, or is a
// simple notice named in simpleNotices.
func TestSlackPostsAreNotifyJobsOrNamedSimpleNotices(t *testing.T) {
	var found []string
	for file, workflow := range slackWorkflows(t) {
		for name, job := range workflow.Jobs {
			if name == "notify" {
				continue
			}
			for _, step := range job.Steps {
				if !readsSlackSecret(step) || slackScript.MatchString(step.Run) {
					continue
				}
				key := file + " " + name + " " + step.Name
				found = append(found, key)
				if !slices.Contains(simpleNotices, key) {
					t.Errorf("%s posts to Slack outside a notify job without a Slack script; "+
						"use the baseline, or name it in simpleNotices if it is one fixed "+
						"sentence with trusted values only", key)
				}
				checkSimpleNotice(t, key, step)
			}
		}
	}
	for _, key := range simpleNotices {
		if !slices.Contains(found, key) {
			t.Errorf("simpleNotices names %q, which is not a step that posts to Slack", key)
		}
	}
}

func readsSlackSecret(step slackStep) bool {
	for _, value := range step.Env {
		for _, secret := range slackSecrets {
			if strings.Contains(value, "secrets."+secret) {
				return true
			}
		}
	}
	return false
}

// checkSimpleNotice checks a simple notice against the standard's form: it runs on
// always(), so a cancelled run posts too; builds its payload with jq; fails when Slack
// refuses it; and logs a notice without its secret.
func checkSimpleNotice(t *testing.T, key string, step slackStep) {
	t.Helper()
	if !stepIf.MatchString(step.If) {
		t.Errorf("%s: if %q does not start with always()", key, step.If)
	}
	if strings.Contains(step.Run, "${{") {
		t.Errorf("%s: run holds an expression; pass it through env", key)
	}
	for name, value := range step.Env {
		if !readsSlackSecret(slackStep{Env: map[string]string{name: value}}) &&
			!trustedExpressions.MatchString(value) {
			t.Errorf("%s: env %s is %q, which a simple notice may not carry; one untrusted "+
				"value makes it a baseline message", key, name, value)
		}
	}
	notice := "::notice title=Slack not configured::"
	for _, want := range []string{"jq -n", "--fail-with-body", notice} {
		if !strings.Contains(step.Run, want) {
			t.Errorf("%s: run does not contain %q", key, want)
		}
	}
}

func TestNotifyJobsRunOnAlwaysAndEveryStepToo(t *testing.T) {
	for _, key := range sortedKeys(notifyJobs(t)) {
		job := notifyJobs(t)[key]
		if !stepIf.MatchString(job.If) {
			t.Errorf("%s: if %q does not start with always()", key, job.If)
		}
		if job.ContinueOnError != nil {
			t.Errorf("%s sets continue-on-error; a post Slack refuses must fail the job", key)
		}
		posts := 0
		for _, step := range job.Steps {
			if !stepIf.MatchString(step.If) {
				t.Errorf("%s %q: if %q does not start with always()", key, step.Name, step.If)
			}
			if slackScript.MatchString(step.Run) {
				posts++
				if step.ID != "post" {
					t.Errorf("%s %q: the post step's id is %q, want post", key, step.Name, step.ID)
				}
			}
		}
		if posts != 1 {
			t.Errorf("%s has %d steps that run a Slack script, want 1", key, posts)
		}
	}
}

// Each notify job ends with the same "Post that the run failed" step: the same bash, no
// action, and the webhook of the job's post step.
func TestNotifyJobsEndWithTheSameFallback(t *testing.T) {
	var first, firstKey string
	for _, key := range sortedKeys(notifyJobs(t)) {
		job := notifyJobs(t)[key]
		last := job.Steps[len(job.Steps)-1]
		if last.Name != runFailedStep {
			t.Errorf("%s: the last step is %q, want %q", key, last.Name, runFailedStep)
			continue
		}
		if want := "${{ always() && steps.post.outcome != 'success' }}"; last.If != want {
			t.Errorf("%s: the fallback's if is %q, want %q", key, last.If, want)
		}
		if last.Uses != "" || last.Shell != "bash" || strings.Contains(last.Run, ".github/") {
			t.Errorf("%s: the fallback must be bash alone, with nothing from the checkout", key)
		}
		if first == "" {
			first, firstKey = last.Run, key
		} else if last.Run != first {
			t.Errorf("%s: the fallback's bash differs from %s's; copy it byte for byte", key,
				firstKey)
		}
		var post string
		for _, step := range job.Steps {
			if step.ID == "post" {
				for name, value := range step.Env {
					if slices.Contains(slackSecrets, name) {
						post = value
					}
				}
			}
		}
		if post == "" || last.Env["WEBHOOK"] != post {
			t.Errorf("%s: the fallback posts to %q, the post step to %q; they must match", key,
				last.Env["WEBHOOK"], post)
		}
	}
}

// run-failed-step.test.ts runs each notify job's fallback, so it lists every workflow
// that has one.
func TestEveryFallbackIsRunByTheTests(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(root, ".github", "scripts", "run-failed-step.test.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range sortedKeys(notifyJobs(t)) {
		file := strings.TrimSuffix(key, " notify")
		if !strings.Contains(string(data), `file: "`+file+`"`) {
			t.Errorf("run-failed-step.test.ts does not run %s's fallback; add it to WORKFLOWS",
				file)
		}
	}
}

// always() runs a job or a step after a cancel too, so it stands only where that is the
// point: notify jobs, the aggregate check, cleanup steps and simple notices.
func TestAlwaysIsUsedOnlyWhereTheStandardAllows(t *testing.T) {
	var found []string
	for file, workflow := range slackWorkflows(t) {
		for name, job := range workflow.Jobs {
			if name == "notify" {
				continue
			}
			if strings.Contains(job.If, "always()") {
				found = append(found, file+" "+name)
			}
			for _, step := range job.Steps {
				if strings.Contains(step.If, "always()") {
					found = append(found, file+" "+name+" "+step.Name)
				}
			}
		}
	}
	sort.Strings(found)
	want := slices.Clone(alwaysOutsideNotify)
	sort.Strings(want)
	if !slices.Equal(found, want) {
		t.Errorf("always() outside notify jobs is at %q, want %q", found, want)
	}
}
