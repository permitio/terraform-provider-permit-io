package workflowfacts

import (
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
		Outputs map[string]string `yaml:"outputs"`
		Steps   []struct {
			ID  string            `yaml:"id"`
			Env map[string]string `yaml:"env"`
			Run string            `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// TestScratchEnvSweep fails when the daily sweep could delete without being asked, could be
// cancelled mid-delete, looks at environments a running job may still use, or does not
// hand the counts scratchenv writes to the Slack message.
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

	var post map[string]string
	for _, step := range workflow.Jobs["notify"].Steps {
		if step.ID == "post" {
			post = step.Env
		}
	}
	handed := map[string]string{
		"exit": "SWEEP_EXIT", "found": "FOUND", "deleted": "DELETED", "failed": "FAILED",
		"mode": "MODE",
	}
	for output, variable := range handed {
		if sweep.Outputs[output] != "${{ steps.sweep.outputs."+output+" }}" {
			t.Errorf("the sweep job's output %s is %q", output, sweep.Outputs[output])
		}
		if post[variable] != "${{ needs.sweep.outputs."+output+" }}" {
			t.Errorf("the post step's %s is %q, want the sweep's %s", variable, post[variable],
				output)
		}
	}
	if post["SWEEP_RESULT"] != "${{ needs.sweep.result }}" {
		t.Errorf("the post step's SWEEP_RESULT is %q", post["SWEEP_RESULT"])
	}
}
