//go:build unix

package scripts

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// curlStub stands in for curl: it writes its arguments, the config they name and its input
// to STUB_DIR, and exits with STUB_EXIT.
const curlStub = `printf '%s\n' "$@" >"$STUB_DIR/args"
while [ $# -gt 0 ]; do
	[ "$1" != --config ] || cat "$2" >"$STUB_DIR/config"
	shift
done
cat >"$STUB_DIR/body"
exit "$STUB_EXIT"
`

type lastStep struct {
	Run string            `yaml:"run"`
	Env map[string]string `yaml:"env"`
}

// notifyLastStep returns the last step of the workflow's notify job, with values in place of
// the expressions in its env.
func notifyLastStep(t *testing.T, file string, values map[string]string) lastStep {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(scriptPath(t), "..", "workflows", file))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []lastStep `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(content, &workflow); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	steps := workflow.Jobs["notify"].Steps
	if len(steps) == 0 {
		t.Fatalf("%s has no notify job with steps", file)
	}
	step := steps[len(steps)-1]
	expression := regexp.MustCompile(`\$\{\{ (.*?) \}\}`)
	for name, text := range step.Env {
		step.Env[name] = expression.ReplaceAllStringFunc(text, func(match string) string {
			value, ok := values[expression.FindStringSubmatch(match)[1]]
			if !ok {
				t.Errorf("%s: %s reads %s, which this test does not know", file, name, match)
			}
			return value
		})
	}
	return step
}

// TestNotifyJobsLastStep runs the step that posts when the Slack action did not start: it
// posts which run gave no message and links it, in the channel of the job's messages, keeps
// the webhook out of curl's arguments and the log, and fails when curl does.
func TestNotifyJobsLastStep(t *testing.T) {
	const (
		repository = "permitio/terraform-provider-permit-io"
		link       = " <https://github.com/" + repository + "/actions/runs/42|View the run>"
		rnd        = "https://hooks.slack.com/services/T000/B000/rnd"
		security   = "https://hooks.slack.com/services/T000/B000/security"
	)
	messages := map[string]struct{ webhook, text string }{
		"coverage.yml": {rnd, ":rotating_light: API spec drift alert: the drift run of " + repository +
			" could not post its result. The drift job ended with cancelled."},
		"release.yml": {rnd, ":x: Release alert: the release workflow of " + repository +
			" could not post its result. The publish job ended with cancelled."},
		"scratch-env-sweep.yml": {rnd, ":rotating_light: Sweep alert: the scratch environment sweep of " +
			repository + " could not post its result. The sweep job ended with cancelled."},
		"security.yml": {security, ":rotating_light: Security alert: the security scan of " + repository +
			" could not post its results, so nothing is known about this scan."},
		"test.yml": {rnd, ":rotating_light: CI alert: the checks on main of " + repository +
			" could not post their result. The CI job ended with cancelled."},
	}
	for file, want := range messages {
		step := notifyLastStep(t, file, map[string]string{
			"github.repository":                                  repository,
			"github.run_id":                                      "42",
			"github.server_url":                                  "https://github.com",
			"needs.ci.result":                                    "cancelled",
			"needs.drift.result":                                 "cancelled",
			"needs.publish.result":                               "cancelled",
			"needs.sweep.result":                                 "cancelled",
			"secrets.PERMITIO_RND_SLACK_WEBHOOK_URL":             rnd,
			"secrets.PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL": security,
		})
		for _, curlExit := range []string{"0", "22"} {
			t.Run(file+" with curl exit "+curlExit, func(t *testing.T) {
				dir := t.TempDir()
				path := stubCommands(t, map[string]string{"curl": curlStub}) +
					string(os.PathListSeparator) + os.Getenv("PATH")
				// These are the options GitHub gives a step's shell: bash.
				cmd := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail",
					writeFile(t, dir, "step.sh", step.Run))
				cmd.Env = []string{"PATH=" + path, "STUB_DIR=" + dir, "STUB_EXIT=" + curlExit}
				for name, value := range step.Env {
					cmd.Env = append(cmd.Env, name+"="+value)
				}
				var output bytes.Buffer
				cmd.Stdout = &output
				cmd.Stderr = &output
				err := cmd.Run()

				if failed := err != nil; failed != (curlExit != "0") {
					t.Errorf("the step ends with %v", err)
				}
				if output.Len() != 0 {
					t.Errorf("the step writes %q to the log", output.String())
				}
				var body map[string]string
				if err := json.Unmarshal([]byte(stubFile(t, dir, "body")), &body); err != nil {
					t.Fatalf("curl posts no JSON: %v", err)
				}
				if text := want.text + link; len(body) != 1 || body["text"] != text {
					t.Errorf("curl posts %q, want the text %q alone", body, text)
				}
				if got := stubFile(t, dir, "config"); got != "url = \""+want.webhook+"\"\n" {
					t.Errorf("curl reads the config %q, want the url %q", got, want.webhook)
				}
				args := stubFile(t, dir, "args")
				if strings.Contains(args, "hooks.slack.com") {
					t.Errorf("curl gets the webhook as an argument:\n%s", args)
				}
				assertContains(t, args, "--fail\n")
			})
		}
	}
}

// stubFile returns what curlStub wrote to name.
func stubFile(t *testing.T, dir, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
