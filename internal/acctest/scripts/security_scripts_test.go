//go:build unix

package scripts

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// readOptional returns the file's content, or "" when it does not exist.
func readOptional(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// fakeCommand writes an executable named name into a new directory that prints stdout's
// file, prints stderr's file to stderr and exits with code, and returns a PATH with that
// directory first.
func fakeCommand(t *testing.T, name, stdout, stderr string, code int) string {
	t.Helper()
	dir := t.TempDir()
	out := writeFile(t, dir, name+".out", stdout)
	errFile := writeFile(t, dir, name+".err", stderr)
	script := "#!/bin/sh\ncat '" + out + "'\ncat '" + errFile + "' >&2\nexit " +
		strconv.Itoa(code) + "\n"
	path := filepath.Join(dir, name)
	// The test's own fake command, which must be executable.
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // G306
		t.Fatal(err)
	}
	return dir + ":" + os.Getenv("PATH")
}

const finishedLog = `{"level":"info","msg":"finished scanning","chunks":12,"bytes":3400}` + "\n"

// A verified secret as TruffleHog prints it, with the secret itself in Raw.
const verifiedResult = `{"DetectorName":"Github","Verified":true,"Raw":"ghp_PLANTEDSECRET",` +
	`"Redacted":"ghp_****","SourceMetadata":{"Data":{"Git":{"file":"a\nb.go","line":7,` +
	`"commit":"fedcba9876543210fedcba9876543210fedcba98"}}}}` + "\n"

// trufflehogRun runs trufflehog-verified.sh with a fake trufflehog and returns what it
// did, the locations file and the step outputs.
func trufflehogRun(t *testing.T, results, log string, code int) (result, string, string) {
	t.Helper()
	dir := t.TempDir()
	locations := filepath.Join(dir, "locations.txt")
	output := writeFile(t, dir, "output", "")
	got := run(t, dir, "trufflehog-verified.sh", map[string]string{
		"PATH":           fakeCommand(t, "trufflehog", results, log, code),
		"LOCATIONS_FILE": locations,
		"GITHUB_OUTPUT":  output,
	})
	return got, readOptional(t, locations), readOptional(t, output)
}

func TestTruffleHogVerifiedPassesWhenItFindsNothing(t *testing.T) {
	got, locations, output := trufflehogRun(t, "", finishedLog, 0)
	if got.code != 0 || locations != "" || output != "verified=0\n" {
		t.Fatalf("exit %d, locations %q, output %q; want 0, none, verified=0", got.code,
			locations, output)
	}
	assertContains(t, got.stdout, "no verified secret in 12 chunks, 3400 bytes")
}

func TestTruffleHogVerifiedFailsOnASecretAndKeepsItOutOfTheLog(t *testing.T) {
	for _, code := range []int{0, 183} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			got, locations, output := trufflehogRun(t, verifiedResult, finishedLog, code)
			if got.code != 1 {
				t.Fatalf("exit %d, want 1", got.code)
			}
			if output != "verified=1\n" {
				t.Errorf("output %q, want verified=1", output)
			}
			want := "• Github (ghp_****): a b.go, line 7, commit fedcba987654\n"
			if locations != want {
				t.Errorf("locations %q, want %q", locations, want)
			}
			assertContains(t, got.stdout,
				"TruffleHog verified 1 secret(s) that still work, found by Github")
			if strings.Contains(locations, "PLANTEDSECRET") {
				t.Errorf("the locations hold the secret: %q", locations)
			}
			for _, text := range []string{got.stdout, got.stderr} {
				if strings.Contains(text, "PLANTEDSECRET") || strings.Contains(text, "b.go") {
					t.Errorf("the secret or its location reached the log:\n%s", text)
				}
			}
		})
	}
}

func TestTruffleHogVerifiedExits2WhenTheScanDidNotComplete(t *testing.T) {
	tests := map[string]struct {
		results, log string
		code         int
		want         string
	}{
		"an error exit": {
			log:  `{"level":"error","msg":"clone failed","error":"boom"}` + "\n",
			code: 2,
			want: "TruffleHog: clone failed: boom",
		},
		"an error that would start a workflow command": {
			log:  `{"level":"error","msg":"clone\nfailed","error":"boom\n::error::x"}` + "\n",
			code: 2,
			want: "TruffleHog: clone failed: boom ::error::x",
		},
		"no finished line": {code: 0, want: "without logging that it finished scanning"},
		"183 with no result": {
			log: finishedLog, code: 183, want: "printed no result",
		},
		"results that are not JSON": {
			results: "not json\n", log: finishedLog, code: 0, want: "not JSON lines",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, _, _ := trufflehogRun(t, tt.results, tt.log, tt.code)
			if got.code != 2 {
				t.Fatalf("exit %d, want 2", got.code)
			}
			assertContains(t, got.stdout, tt.want)
		})
	}
}

func TestTruffleHogVerifiedNeedsLocationsFile(t *testing.T) {
	got := run(t, t.TempDir(), "trufflehog-verified.sh", nil)
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stdout, "LOCATIONS_FILE is not set")
}

// queueRun runs dependabot-queue.sh with a fake gh and returns what it did and the step
// outputs.
func queueRun(t *testing.T, prs string, code int) (result, string) {
	t.Helper()
	dir := t.TempDir()
	output := writeFile(t, dir, "output", "")
	got := run(t, dir, "dependabot-queue.sh", map[string]string{
		"PATH":              fakeCommand(t, "gh", prs, "", code),
		"GITHUB_REPOSITORY": "permitio/terraform-provider-permit-io",
		"GITHUB_OUTPUT":     output,
	})
	return got, readOptional(t, output)
}

func TestDependabotQueueCountsTheOpenPullRequests(t *testing.T) {
	got, output := queueRun(t, `[{"createdAt":"2020-01-01T00:00:00Z"},`+
		`{"createdAt":"2999-01-01T00:00:00Z"}]`, 0)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if !strings.HasPrefix(output, "open=2\noldest_days=") || output == "open=2\noldest_days=\n" {
		t.Errorf("output %q, want open=2 and the oldest one's age", output)
	}
}

func TestDependabotQueueLeavesTheAgeEmptyWhenNoneIsOpen(t *testing.T) {
	got, output := queueRun(t, "[]", 0)
	if got.code != 0 || output != "open=0\noldest_days=\n" {
		t.Fatalf("exit %d, output %q; want 0 and open=0 with no age", got.code, output)
	}
}

func TestDependabotQueueFailsWhenGHFails(t *testing.T) {
	got, output := queueRun(t, "", 1)
	if got.code != 1 || output != "" {
		t.Fatalf("exit %d, output %q; want 1 and no output", got.code, output)
	}
	assertContains(t, got.stdout, "Dependabot queue not counted")
}
