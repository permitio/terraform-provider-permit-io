package workflowfacts

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// acceptanceStep is one step of the acceptance job in checks.yml: its name, condition,
// whether a failure fails the job, its time limit and its command.
type acceptanceStep struct {
	Name            string `yaml:"name"`
	If              string `yaml:"if"`
	ContinueOnError bool   `yaml:"continue-on-error"`
	TimeoutMinutes  int    `yaml:"timeout-minutes"`
	Run             string `yaml:"run"`
}

// acceptanceSteps is the part of checks.yml that TestScratchEnvironmentIsDeletedAfterAFailure
// reads: the steps of the test job.
type acceptanceSteps struct {
	Jobs map[string]struct {
		Steps []acceptanceStep `yaml:"steps"`
	} `yaml:"jobs"`
}

// indexOfStep returns the index of the step with the name in steps, or -1.
func indexOfStep(steps []acceptanceStep, name string) int {
	for i, step := range steps {
		if step.Name == name {
			return i
		}
	}
	return -1
}

// TestScratchEnvironmentIsDeletedAfterAFailure fails when the scratch environment is not
// created before every acceptance test step and deleted after them, or when the delete
// step does not run after a failed test, does not gate on the key the create step records
// before its request, fails the job, or has no time limit above scratchenv's three minutes.
// A run that fails a test must still delete the environment it created.
func TestScratchEnvironmentIsDeletedAfterAFailure(t *testing.T) {
	var workflow acceptanceSteps
	content := readRepoFile(t, ".github/workflows/checks.yml")
	if err := yaml.Unmarshal([]byte(content), &workflow); err != nil {
		t.Fatal(err)
	}
	steps := workflow.Jobs["test"].Steps
	create := indexOfStep(steps, "Create the scratch environment")
	deleteAt := indexOfStep(steps, "Delete the scratch environment")
	if create < 0 {
		t.Fatal("checks.yml has no step named Create the scratch environment in the test job")
	}
	if deleteAt < 0 {
		t.Fatal("checks.yml has no step named Delete the scratch environment in the test job")
	}
	if create > deleteAt {
		t.Errorf("the delete step (index %d) runs before the create step (index %d)", deleteAt, create)
	}
	testSteps := 0
	for i, step := range steps {
		if !strings.HasPrefix(step.Name, "Run the ") || !strings.Contains(step.Name, "acceptance tests") {
			continue
		}
		testSteps++
		if i < create || i > deleteAt {
			t.Errorf("acceptance test step %q (index %d) is outside create and delete", step.Name, i)
		}
	}
	if testSteps == 0 {
		t.Fatal("checks.yml has no acceptance test step in the test job")
	}
	deleteIf := steps[deleteAt].If
	if !strings.Contains(deleteIf, "always()") {
		t.Errorf("the delete step's condition %q does not run after a failed test", deleteIf)
	}
	if !strings.Contains(deleteIf, "env.TF_ACC_ENVIRONMENT_KEY != ''") {
		t.Errorf("the delete step's condition %q does not gate on the recorded key", deleteIf)
	}
	deleteStep := steps[deleteAt]
	if !deleteStep.ContinueOnError {
		t.Error("a leftover fails the job: the delete step has no continue-on-error")
	}
	if deleteStep.TimeoutMinutes <= 3 {
		t.Errorf("the delete step's timeout-minutes %d is not above scratchenv's 3 minutes",
			deleteStep.TimeoutMinutes)
	}
	if !strings.Contains(deleteStep.Run, "scratchenv\" delete") {
		t.Errorf("the delete step runs %q, not scratchenv delete", deleteStep.Run)
	}
}
