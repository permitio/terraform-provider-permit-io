package workflowfacts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The Slack rules of the workflows: permitio/actions/slack-notify posts every message, from
// a notify job or a step of postsOutsideNotify, and each notify job ends with the same bash,
// which posts that the action did not start (internal/acctest/scripts runs it). actionlint
// does not read a message's config, so these tests check that it is JSON and that the jobs,
// steps, outputs, files and pages it names exist.

const (
	// slackNotify is the action that posts every message.
	slackNotify = "permitio/actions/slack-notify@"
	// notPostedStep is the name of a notify job's last step.
	notPostedStep = "Post that the message was not posted"
)

// slackSecrets are the only secrets a workflow may post to Slack with: the R&D channel's
// and the security channel's webhooks.
var slackSecrets = []string{
	"PERMITIO_RND_SLACK_WEBHOOK_URL",
	"PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
}

// postsOutsideNotify are the steps that post to Slack from another job than notify, by
// "file job step": where the verified secrets are, which only the job that scanned knows.
var postsOutsideNotify = []string{
	"security.yml trufflehog Post where the verified secrets are to Slack",
}

// alwaysOutsideNotify lists, by "file job" or "file job step", where always() may stand
// outside a notify job: the CI check and the cleanup steps.
var alwaysOutsideNotify = []string{
	"test.yml ci",
	"checks.yml test Delete the project-key test's environment",
	"checks.yml test Delete the scratch environment",
}

// workflowSecrets are the only secrets the workflows read: organization secrets shared with
// this repository, the two Slack webhooks and the acceptance tests' project-level Permit
// key; and the release key and its passphrase, secrets of the release environment. A secret
// not listed here is a typo or one the repository does not have, and one listed that
// nothing reads should be deleted.
var workflowSecrets = []string{
	"GPG_PRIVATE_KEY",
	"PASSPHRASE",
	"PERMITIO_RND_SLACK_WEBHOOK_URL",
	"PERMITIO_SDK_CI_PROJECT_API_KEY",
	"PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
}

var (
	// stepIf matches a notify job's step condition: always(), alone or before more.
	stepIf = regexp.MustCompile(`^\$\{\{ always\(\)(?: && .+)? \}\}$`)
	// secretRef matches a read of a secret by name: secrets.NAME, or secrets[...], which
	// TestWorkflowsReadOnlyTheRepositorySecrets refuses.
	secretRef = regexp.MustCompile(`secrets(?:\.([A-Za-z0-9_]+)|\s*\[)`)
	// inheritSecrets matches a reusable workflow call that passes every secret.
	inheritSecrets = regexp.MustCompile(`secrets:\s*inherit`)
	// webhookInput matches the value of the action's webhook-url input.
	webhookInput = regexp.MustCompile(`^\$\{\{ secrets\.([A-Z_]+) \}\}$`)
	// pinnedSlackNotify matches the action at a commit.
	pinnedSlackNotify = regexp.MustCompile(`^` + slackNotify + `[0-9a-f]{40}$`)
	expression        = regexp.MustCompile(`(?s)\$\{\{ ?(.*?) ?\}\}`)
	// trustedText matches the expressions that the last step's text may hold, since nothing
	// escapes it: the repository and a job's result.
	trustedText = regexp.MustCompile(`^(?:github\.repository|needs\.[a-z0-9_-]+\.result)$`)
	// fixedText matches an expression that picks one of the sentences written in it.
	fixedText = regexp.MustCompile(
		`^(?:needs\.[a-z0-9_-]+\.(?:result|outputs\.[a-z0-9_-]+) == '[^']*' && '[^']*' \|\| )+'[^']*'$`)
	placeholder = regexp.MustCompile(`\{(needs|steps)\.([a-z0-9_-]+)\.([a-z]+)(?:\.([a-z0-9_-]+))?\}`)
	neededJob   = regexp.MustCompile(`\bneeds\.([a-z0-9_-]+)\.`)
	tempFile    = regexp.MustCompile(`\{env\.RUNNER_TEMP\}/([a-z0-9/._-]+)`)
	pageLink    = regexp.MustCompile(`\{run\.repository-url\}/blob/main/([A-Za-z0-9/._-]+)(?:#([a-z0-9_-]+))?`)
)

type slackStep struct {
	Name            string            `yaml:"name"`
	ID              string            `yaml:"id"`
	If              string            `yaml:"if"`
	Uses            string            `yaml:"uses"`
	Run             string            `yaml:"run"`
	Shell           string            `yaml:"shell"`
	ContinueOnError any               `yaml:"continue-on-error"`
	Env             map[string]string `yaml:"env"`
	With            map[string]string `yaml:"with"`
}

func (s slackStep) posts() bool {
	return strings.HasPrefix(s.Uses, slackNotify)
}

type slackJob struct {
	If              string            `yaml:"if"`
	Needs           any               `yaml:"needs"`
	Outputs         map[string]string `yaml:"outputs"`
	ContinueOnError any               `yaml:"continue-on-error"`
	Steps           []slackStep       `yaml:"steps"`
}

type slackWorkflow struct {
	Jobs map[string]slackJob `yaml:"jobs"`
}

func parseSlackWorkflow(t *testing.T, file, content string) slackWorkflow {
	t.Helper()
	var workflow slackWorkflow
	if err := yaml.Unmarshal([]byte(content), &workflow); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return workflow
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

// slackProblems returns what the workflow content breaks of the Slack rules.
func slackProblems(t *testing.T, file, content string) []string {
	t.Helper()
	workflow := parseSlackWorkflow(t, file, content)
	var problems []string
	webhooks := 0
	for _, id := range sortedKeys(workflow.Jobs) {
		job, at := workflow.Jobs[id], file+" "+id
		for _, step := range job.Steps {
			switch {
			case step.posts():
				webhooks++
				problems = append(problems, postProblems(at, id, job, step)...)
				problems = append(problems, configProblems(t, at, content, workflow, job, step)...)
			case strings.Contains(strings.ToLower(step.Uses), "slack"):
				problems = append(problems, fmt.Sprintf(
					"%s uses %s; post with %s", at, step.Uses, slackNotify))
			}
		}
		if id == "notify" {
			webhooks++
			problems = append(problems, notifyProblems(at, workflow, job)...)
		}
	}
	reads := 0
	for _, match := range secretRef.FindAllStringSubmatch(content, -1) {
		if slices.Contains(slackSecrets, match[1]) {
			reads++
		}
	}
	if reads != webhooks {
		problems = append(problems, fmt.Sprintf("%s reads a Slack webhook in %d places, want %d: "+
			"the webhook-url of each post and the WEBHOOK of each notify job's last step", file,
			reads, webhooks))
	}
	return problems
}

// postProblems checks a step that posts with the action.
func postProblems(at, id string, job slackJob, step slackStep) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, at+" "+step.Name+": "+fmt.Sprintf(format, args...))
	}
	if id != "notify" && !slices.Contains(postsOutsideNotify, at+" "+step.Name) {
		add("posts to Slack outside a notify job; move it there, or name it in postsOutsideNotify")
	}
	if !pinnedSlackNotify.MatchString(step.Uses) {
		add("uses %s, which is not at a commit", step.Uses)
	}
	if step.ContinueOnError != nil {
		add("sets continue-on-error; a post Slack refuses must fail the job")
	}
	if _, set := step.With["dry-run"]; set {
		add("sets dry-run, with which nothing is posted")
	}
	webhook := webhookInput.FindStringSubmatch(step.With["webhook-url"])
	if webhook == nil || !slices.Contains(slackSecrets, webhook[1]) {
		add("webhook-url is %q, not one of the secrets %v", step.With["webhook-url"], slackSecrets)
	}
	if job.Needs != nil && step.With["needs"] != "${{ toJSON(needs) }}" {
		add("needs is %q, want ${{ toJSON(needs) }}", step.With["needs"])
	}
	config := step.With["config"]
	readsSteps := strings.Contains(config, "{steps.") || strings.Contains(config, `"step":`)
	if readsSteps && step.With["steps"] != "${{ toJSON(steps) }}" {
		add("steps is %q, want ${{ toJSON(steps) }}", step.With["steps"])
	}
	return problems
}

// notifyProblems checks a notify job: it and each of its steps run after a failure or a
// cancel, it posts once, it needs every other job, and its last step posts that the action
// did not start.
func notifyProblems(at string, workflow slackWorkflow, job slackJob) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, at+": "+fmt.Sprintf(format, args...))
	}
	if !stepIf.MatchString(job.If) {
		add("if %q does not start with always()", job.If)
	}
	if job.ContinueOnError != nil {
		add("sets continue-on-error; a post Slack refuses must fail the job")
	}
	needs := stringValues(job.Needs)
	for _, id := range sortedKeys(workflow.Jobs) {
		if id != "notify" && !slices.Contains(needs, id) {
			add("does not need the job %s, so no message reports it", id)
		}
	}
	posts := 0
	var post slackStep
	for _, step := range job.Steps {
		if !stepIf.MatchString(step.If) {
			add("the if %q of the step %q does not start with always()", step.If, step.Name)
		}
		if step.posts() {
			posts++
			post = step
		}
	}
	if posts != 1 || post.ID != "post" {
		add("posts in %d steps, the last with the id %q; want one with the id post", posts, post.ID)
	}
	last := job.Steps[len(job.Steps)-1]
	if last.Name != notPostedStep {
		add("the last step is %q, want %q", last.Name, notPostedStep)
		return problems
	}
	if want := "${{ always() && steps.post.outputs.outcome == '' }}"; last.If != want {
		add("the last step's if is %q, want %q", last.If, want)
	}
	if last.ContinueOnError != nil {
		add("the last step sets continue-on-error; a post Slack refuses must fail the job")
	}
	if last.Uses != "" || last.Shell != "bash" || strings.Contains(last.Run, ".github/") {
		add("the last step must be bash alone, with nothing from the checkout")
	}
	if strings.Contains(last.Run, "${{") {
		add("the last step's run holds an expression; pass it through env")
	}
	if last.Env["WEBHOOK"] != post.With["webhook-url"] {
		add("the last step posts to %q, the post step to %q; they must match",
			last.Env["WEBHOOK"], post.With["webhook-url"])
	}
	for _, match := range expression.FindAllStringSubmatch(last.Env["TEXT"], -1) {
		if !trustedText.MatchString(match[1]) {
			add("the last step's TEXT reads %s, which nothing escapes there", match[1])
		}
	}
	return problems
}

// configProblems checks the config of a message.
func configProblems(
	t *testing.T, at, content string, workflow slackWorkflow, job slackJob, step slackStep,
) []string {
	t.Helper()
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, at+" "+step.Name+": the config "+fmt.Sprintf(format, args...))
	}
	text := step.With["config"]
	for _, match := range expression.FindAllStringSubmatch(text, -1) {
		if !fixedText.MatchString(match[1]) {
			add("holds ${{ %s }}, whose value nothing escapes; use a {placeholder}", match[1])
		}
	}
	var config any
	if err := json.Unmarshal([]byte(expression.ReplaceAllString(text, "x")), &config); err != nil {
		add("is not JSON: %v", err)
	}
	var stepIDs []string
	for _, other := range job.Steps {
		stepIDs = append(stepIDs, other.ID)
	}
	needs := stringValues(job.Needs)
	reported := append(namesIn(config, "job"), namesIn(config, "publish-job")...)
	steps := namesIn(config, "step")
	for _, match := range placeholder.FindAllStringSubmatch(text, -1) {
		if match[1] == "steps" {
			steps = append(steps, match[2])
		}
		if _, set := workflow.Jobs[match[2]].Outputs[match[4]]; match[1] == "needs" &&
			match[3] == "outputs" && !set {
			add("reads %s, which the job does not set", match[0])
		}
	}
	for _, match := range neededJob.FindAllStringSubmatch(text, -1) {
		reported = append(reported, match[1])
	}
	for _, name := range reported {
		if !slices.Contains(needs, name) {
			add("names the job %s, which this job does not need", name)
		}
	}
	for _, name := range needs {
		if !slices.Contains(reported, name) {
			add("does not report the job %s", name)
		}
	}
	for _, name := range steps {
		if !slices.Contains(stepIDs, name) {
			add("names the step %s, which this job does not have", name)
		}
	}
	for _, match := range tempFile.FindAllStringSubmatch(text, -1) {
		if !strings.Contains(content, "$RUNNER_TEMP/"+match[1]) &&
			!strings.Contains(content, "${{ runner.temp }}/"+match[1]) {
			add("reads the file %s, which no step writes", match[1])
		}
	}
	for _, match := range pageLink.FindAllStringSubmatch(text, -1) {
		if !pageExists(t, match[1], match[2]) {
			add("links to %s, which does not exist", strings.TrimPrefix(match[0],
				"{run.repository-url}/blob/main/"))
		}
	}
	return problems
}

// namesIn returns the texts that value, decoded from JSON, holds under key at any depth.
func namesIn(value any, key string) []string {
	var names []string
	switch value := value.(type) {
	case map[string]any:
		if name, ok := value[key].(string); ok {
			names = append(names, name)
		}
		for _, name := range sortedKeys(value) {
			names = append(names, namesIn(value[name], key)...)
		}
	case []any:
		for _, item := range value {
			names = append(names, namesIn(item, key)...)
		}
	}
	return names
}

// pageExists reports whether the repository has the file, and a heading in it whose anchor
// on GitHub is anchor unless that is empty.
func pageExists(t *testing.T, file, anchor string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil || anchor == "" {
		return err == nil
	}
	dropped := regexp.MustCompile(`[^\w\- ]`)
	headings := regexp.MustCompile(`(?m)^#+ (.+?)\r?$`)
	for _, heading := range headings.FindAllStringSubmatch(string(data), -1) {
		name := dropped.ReplaceAllString(strings.ToLower(heading[1]), "")
		if strings.ReplaceAll(name, " ", "-") == anchor {
			return true
		}
	}
	return false
}

func TestSlackMessages(t *testing.T) {
	var outside, notify []string
	var first, firstFile string
	files := workflowFiles(t)
	for _, file := range sortedKeys(files) {
		for _, problem := range slackProblems(t, file, files[file]) {
			t.Error(problem)
		}
		workflow := parseSlackWorkflow(t, file, files[file])
		for _, id := range sortedKeys(workflow.Jobs) {
			for _, step := range workflow.Jobs[id].Steps {
				if step.posts() && id != "notify" {
					outside = append(outside, file+" "+id+" "+step.Name)
				}
				if step.Name != notPostedStep {
					continue
				}
				notify = append(notify, file+" "+id)
				if first == "" {
					first, firstFile = step.Run, file
				} else if step.Run != first {
					t.Errorf("%s: the last step's bash differs from %s's; copy it byte for byte",
						file, firstFile)
				}
			}
		}
	}
	want := []string{
		"coverage.yml notify", "release.yml notify", "scratch-env-sweep.yml notify",
		"security.yml notify", "test.yml notify",
	}
	if !slices.Equal(notify, want) {
		t.Errorf("the jobs that end with %q are %q, want %q", notPostedStep, notify, want)
	}
	if !slices.Equal(outside, postsOutsideNotify) {
		t.Errorf("the posts outside notify jobs are %q, want postsOutsideNotify: %q", outside,
			postsOutsideNotify)
	}
}

// Each case plants one mistake in a workflow of this repository.
func TestSlackProblemsPlanted(t *testing.T) {
	const (
		rnd  = "${{ secrets.PERMITIO_RND_SLACK_WEBHOOK_URL }}"
		post = "        id: post\n"
		with = "        with:\n          webhook-url: " + rnd + "\n"
	)
	cases := map[string]struct{ file, old, new, want string }{
		"another Slack action": {
			"release.yml", "uses: permitio/actions/slack-notify@", "uses: slackapi/slack-github-action@",
			"uses slackapi/slack-github-action@",
		},
		"an action at a tag": {
			"coverage.yml", "slack-notify@", "slack-notify@v1 # ",
			"is not at a commit",
		},
		"a post in another job": {
			"coverage.yml", "  notify:\n", "  tell:\n", "posts to Slack outside a notify job",
		},
		"a refused post that passes": {
			"coverage.yml", post, post + "        continue-on-error: true\n", "sets continue-on-error",
		},
		"a dry run left in": {
			"coverage.yml", with, with + "          dry-run: true\n", "sets dry-run",
		},
		"another secret as the webhook": {
			"coverage.yml", "webhook-url: " + rnd, "webhook-url: ${{ secrets.PASSPHRASE }}",
			"not one of the secrets",
		},
		"the webhook in another step": {
			"coverage.yml", post, post + "        env:\n          URL: " + rnd + "\n",
			"reads a Slack webhook in 3 places, want 2",
		},
		"no results of the jobs": {
			"coverage.yml", "          needs: ${{ toJSON(needs) }}\n", "", `needs is ""`,
		},
		"no results of the steps": {
			"release.yml", "          steps: ${{ toJSON(steps) }}\n", "", `steps is ""`,
		},
		"a notify job that a failure skips": {
			"coverage.yml", "    needs: [drift]\n    if: ${{ always() }}\n", "    needs: [drift]\n",
			`if "" does not start with always()`,
		},
		"a step that a failure skips": {
			"coverage.yml", post + "        if: ${{ always() }}\n", post,
			`of the step "Post the result to Slack" does not start with always()`,
		},
		"a job that no message reports": {
			"release.yml", "attest, publish, verify]\n    if: ${{ always() }}",
			"attest, publish]\n    if: ${{ always() }}", "does not need the job verify",
		},
		"a post in the job of the required check": {
			"test.yml", "        run: .github/scripts/ci-check-needed-jobs.sh\n",
			"        run: .github/scripts/ci-check-needed-jobs.sh\n" +
				"      - uses: permitio/actions/slack-notify@v1\n",
			"test.yml ci : posts to Slack outside a notify job",
		},
		"a needed job that the config leaves out": {
			"release.yml", "                {\"job\": \"attest\", \"title\": \"Attest the release files\"},\n", "",
			"does not report the job attest",
		},
		"a post step with another id": {
			"coverage.yml", post, "        id: slack\n", `with the id "slack"; want one with the id post`,
		},
		"no last step": {
			"coverage.yml", notPostedStep, "Post again", `the last step is "Post again"`,
		},
		"a last step that posts twice": {
			"coverage.yml", "always() && steps.post.outputs.outcome == ''", "always()",
			"the last step's if is",
		},
		"a last step that needs the checkout": {
			"coverage.yml", "          jq -n --arg text", "          .github/scripts/x.sh\n          jq -n --arg text",
			"must be bash alone",
		},
		"a last step with another channel": {
			"coverage.yml", "WEBHOOK: " + rnd,
			"WEBHOOK: ${{ secrets.PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL }}", "they must match",
		},
		"a last step whose text holds a branch": {
			"coverage.yml", "the drift run of ${{ github.repository }}", "the drift run of ${{ github.ref_name }}",
			"TEXT reads github.ref_name",
		},
		"a config with outside text": {
			"release.yml", "\"latest\": \"{steps.latest.outputs.tag}\"",
			"\"latest\": \"${{ steps.latest.outputs.tag }}\"", "whose value nothing escapes",
		},
		"a config that is not JSON": {
			"coverage.yml", "\"post\": \"manual\",", "\"post\": \"manual\"", "is not JSON",
		},
		"an output that the job does not set": {
			"coverage.yml", "{needs.drift.outputs.status}", "{needs.drift.outputs.state}",
			"reads {needs.drift.outputs.state}, which the job does not set",
		},
		"a job that is not needed": {
			"coverage.yml", "\"job\": \"drift\"", "\"job\": \"drifts\"", "names the job drifts",
		},
		"a step that the job does not have": {
			"security.yml", "\"step\": \"queue\"", "\"step\": \"count\"", "names the step count",
		},
		"a file that no step writes": {
			"security.yml", "{env.RUNNER_TEMP}/govulncheck/release.json",
			"{env.RUNNER_TEMP}/govulncheck/latest.json", "reads the file govulncheck/latest.json",
		},
		"a link to a heading that is not there": {
			"scratch-env-sweep.yml", "#leftover-scratch-environments\"", "#leftovers\"",
			"links to CONTRIBUTING.md#leftovers",
		},
		"a link to a page that is not there": {
			"security.yml", "/blob/main/SECURITY.md)", "/blob/main/SECURE.md)", "links to SECURE.md",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			content := workflowFiles(t)[tc.file]
			if count := strings.Count(content, tc.old); count != 1 {
				t.Fatalf("%s holds %q %d times, want 1", tc.file, tc.old, count)
			}
			problems := slackProblems(t, tc.file, strings.Replace(content, tc.old, tc.new, 1))
			checkPlanted(t, problems, tc.want)
		})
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

// always() runs a job or a step after a cancel too, so it stands only where that is the
// point: notify jobs, the CI check and cleanup steps.
func TestAlwaysIsUsedOnlyWhereItIsExpected(t *testing.T) {
	var found []string
	for file, content := range workflowFiles(t) {
		for name, job := range parseSlackWorkflow(t, file, content).Jobs {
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
