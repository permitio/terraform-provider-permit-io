//go:build unix

package scripts

import (
	"path/filepath"
	"strings"
	"testing"
)

const ciFailureScript = "report-ci-failure.sh"

// ciFailure runs report-ci-failure.sh on the needs context and returns the result and
// the message it wrote.
func ciFailure(t *testing.T, needs string) (result, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "slack.txt")
	got := run(t, "", ciFailureScript, map[string]string{
		"NEEDS":      needs,
		"REPOSITORY": "permitio/terraform-provider-permit-io",
		"RUN_URL":    "https://example.invalid/run/1",
	}, file)
	return got, readOptional(t, file)
}

func TestCIFailureNamesTheJobsThatDidNotSucceed(t *testing.T) {
	got, message := ciFailure(t, `{"build":{"result":"success"},"test":{"result":"failure"},`+
		`"offline":{"result":"cancelled"},"dependency-review":{"result":"skipped"}}`)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, message, ":x: permitio/terraform-provider-permit-io CI failed on main.")
	assertContains(t, message, "Jobs that did not succeed: test (failure), offline (cancelled).")
	assertContains(t, message, "<https://example.invalid/run/1|View the run>")
}

func TestCIFailureDoesNotListASkippedDependencyReview(t *testing.T) {
	got, message := ciFailure(t, `{"build":{"result":"success"},`+
		`"dependency-review":{"result":"skipped"},"test":{"result":"failure"}}`)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if strings.Contains(message, "dependency-review") {
		t.Errorf("message %q lists the skipped dependency review", message)
	}
	assertContains(t, message, "Jobs that did not succeed: test (failure).")
}

func TestCIFailureListsAnOtherSkippedJob(t *testing.T) {
	_, message := ciFailure(t, `{"build":{"result":"skipped"},"test":{"result":"failure"}}`)
	assertContains(t, message, "Jobs that did not succeed: build (skipped), test (failure).")
}

func TestCIFailureSaysSoWhenNoJobNamesAFailure(t *testing.T) {
	_, message := ciFailure(t, `{"build":{"result":"success"},"test":{"result":"success"}}`)
	assertContains(t, message,
		":x: permitio/terraform-provider-permit-io CI failed on main, and no job that did not "+
			"succeed was named.")
}

func TestCIFailureFailsWhenTheResultsAreNotJSON(t *testing.T) {
	got, _ := ciFailure(t, `not json`)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stdout+got.stderr, "::error title=CI::Could not read the job results.")
}

func TestCIFailureNeedsItsVariables(t *testing.T) {
	file := filepath.Join(t.TempDir(), "slack.txt")
	got := run(t, "", ciFailureScript, map[string]string{"NEEDS": "{}"}, file)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stderr, "REPOSITORY is not set")
}

func TestCIFailureNeedsOneFile(t *testing.T) {
	got := run(t, "", ciFailureScript, map[string]string{"NEEDS": "{}"})
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
}
