package workflowfacts

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// sweepWorkflow is the part of scratch-env-sweep.yml that TestScratchEnvSweep reads.
type sweepWorkflow struct {
	On struct {
		WorkflowDispatch struct {
			Inputs map[string]struct {
				Type    string `yaml:"type"`
				Default any    `yaml:"default"`
			} `yaml:"inputs"`
		} `yaml:"workflow_dispatch"`
	} `yaml:"on"`
	Concurrency struct {
		CancelInProgress any `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Env  map[string]string `yaml:"env"`
	Jobs map[string]struct {
		If      string            `yaml:"if"`
		Outputs map[string]string `yaml:"outputs"`
		Steps   []struct {
			ID   string            `yaml:"id"`
			Env  map[string]string `yaml:"env"`
			Run  string            `yaml:"run"`
			With map[string]string `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// TestScratchEnvSweep fails when the daily sweep could delete without being asked, could be
// cancelled mid-delete, looks at environments a running job may still use, does not hand
// the counts scratchenv writes to the Slack message, or posts nothing about a scheduled
// sweep that gave no count.
func TestScratchEnvSweep(t *testing.T) {
	var workflow sweepWorkflow
	content := readRepoFile(t, ".github/workflows/scratch-env-sweep.yml")
	if err := yaml.Unmarshal([]byte(content), &workflow); err != nil {
		t.Fatal(err)
	}
	input, found := workflow.On.WorkflowDispatch.Inputs["delete"]
	if !found || input.Type != "boolean" || input.Default != false {
		t.Errorf("the delete input is %+v, want a boolean that defaults to false", input)
	}
	if workflow.Concurrency.CancelInProgress != false {
		t.Errorf("cancel-in-progress is %v, want false", workflow.Concurrency.CancelInProgress)
	}
	// checks.yml's acceptance job stops after 20 minutes; GitHub stops any job after 6 hours.
	if hours, err := strconv.Atoi(workflow.Env["MAX_AGE_HOURS"]); err != nil || hours < 6 {
		t.Errorf("MAX_AGE_HOURS is %q, want 6 or more", workflow.Env["MAX_AGE_HOURS"])
	}

	sweep := workflow.Jobs["sweep"]
	var deleteGate, run string
	for _, step := range sweep.Steps {
		if step.ID == "sweep" {
			deleteGate, run = step.Env["SCRATCH_ENV_DELETE"], step.Run
		}
	}
	for _, want := range []string{
		"github.event_name == 'workflow_dispatch' && inputs.delete",
		"github.event_name == 'schedule' && vars.SCRATCH_ENV_SWEEP == 'delete'",
	} {
		if !strings.Contains(deleteGate, want) {
			t.Errorf("the sweep step's SCRATCH_ENV_DELETE %q does not hold %q", deleteGate, want)
		}
	}
	if !strings.Contains(run, `scratchenv" sweep`) {
		t.Errorf("the sweep step runs %q, not scratchenv sweep", run)
	}

	var config map[string]string
	for _, step := range workflow.Jobs["notify"].Steps {
		if step.ID != "post" {
			continue
		}
		if err := json.Unmarshal([]byte(step.With["config"]), &config); err != nil {
			t.Fatalf("the message's config: %v", err)
		}
	}
	handed := map[string]string{
		"exit": "exit-code", "found": "found", "deleted": "deleted", "failed": "failed",
		"mode": "mode",
	}
	for output, option := range handed {
		if sweep.Outputs[output] != "${{ steps.sweep.outputs."+output+" }}" {
			t.Errorf("the sweep job's output %s is %q", output, sweep.Outputs[output])
		}
		if config[option] != "{needs.sweep.outputs."+output+"}" {
			t.Errorf("the message's %s is %q, want the sweep's %s", option, config[option],
				output)
		}
	}
	if config["job"] != "sweep" || config["max-age-hours"] != "{env.MAX_AGE_HOURS}" {
		t.Errorf("the message's job is %q and its max-age-hours %q", config["job"],
			config["max-age-hours"])
	}
	// An output that was not set is null, and GitHub's null != '0' is false.
	if gate := workflow.Jobs["notify"].If; !strings.Contains(gate,
		"needs.sweep.outputs.found == '' || needs.sweep.outputs.found != '0'") {
		t.Errorf("the notify job's if %q does not hold for a sweep without a count", gate)
	}
}
