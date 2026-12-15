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
// before its request, fails the job, or has no time limit above scratchenv's three minutes;
// and the same for the environment TestAccProjectKeyEnvironment creates. A run that fails a
// test must still delete the environments it created.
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
	checkDeleteStep(t, steps[deleteAt], "TF_ACC_ENVIRONMENT_KEY")

	project := indexOfStep(steps, "Run the project-key acceptance tests")
	newDelete := indexOfStep(steps, "Delete the project-key test's environment")
	if project < 0 || newDelete < 0 {
		t.Fatal("checks.yml's test job has no project-key test step or no step that deletes " +
			"the environment TestAccProjectKeyEnvironment creates")
	}
	if newDelete < project {
		t.Errorf("the project-key test's delete step (index %d) runs before its tests (index %d)",
			newDelete, project)
	}
	// The key goes to GITHUB_ENV before go test starts, in the scratch form the sweep takes.
	run := steps[project].Run
	record := strings.Index(run, `>>"$GITHUB_ENV"`)
	if !strings.Contains(run, `TF_ACC_NEW_ENVIRONMENT_KEY="${TF_ACC_ENVIRONMENT_KEY}-env"`) ||
		record < 0 || record > strings.Index(run, "go test") {
		t.Errorf("the project-key test step does not record TF_ACC_NEW_ENVIRONMENT_KEY, "+
			"the run's key with -env, in GITHUB_ENV before go test: %q", run)
	}
	checkDeleteStep(t, steps[newDelete], "TF_ACC_NEW_ENVIRONMENT_KEY")
	deletesNew := `TF_ACC_ENVIRONMENT_KEY="${TF_ACC_NEW_ENVIRONMENT_KEY}"`
	if !strings.Contains(steps[newDelete].Run, deletesNew) {
		t.Errorf("the project-key test's delete step does not delete "+
			"TF_ACC_NEW_ENVIRONMENT_KEY: %q", steps[newDelete].Run)
	}
}

// checkDeleteStep fails when a step that deletes a scratch environment does not run after
// a failed or cancelled step, does not gate on the key recorded before the environment was
// made, fails the job, has no time limit above scratchenv's three minutes, or does not run
// scratchenv delete.
func checkDeleteStep(t *testing.T, step acceptanceStep, key string) {
	t.Helper()
	if !strings.HasPrefix(step.If, "always()") {
		t.Errorf("%s: the condition %q does not start with always()", step.Name, step.If)
	}
	if !strings.Contains(step.If, "env."+key+" != ''") {
		t.Errorf("%s: the condition %q does not gate on the recorded %s", step.Name, step.If, key)
	}
	if !step.ContinueOnError {
		t.Errorf("%s: a leftover fails the job: the step has no continue-on-error", step.Name)
	}
	if step.TimeoutMinutes <= 3 {
		t.Errorf("%s: timeout-minutes %d is not above scratchenv's 3 minutes", step.Name,
			step.TimeoutMinutes)
	}
	if !strings.Contains(step.Run, `scratchenv" delete`) {
		t.Errorf("%s: runs %q, not scratchenv delete", step.Name, step.Run)
	}
}
