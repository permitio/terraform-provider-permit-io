//go:build unix

package scripts

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// digestFail is the answer that makes the fake gh fail a request.
const digestFail = "fail"

// fakeGH writes a gh that answers "pr list" with prJSON and "run list" with runJSON, or
// exits 1 for a request whose answer is digestFail, and returns the directory to put
// first on PATH.
func fakeGH(t *testing.T, prJSON, runJSON string) string {
	t.Helper()
	dir := t.TempDir()
	answer := func(json string) string {
		if json == digestFail {
			return `echo "gh: request failed" >&2; exit 1`
		}
		return "cat <<'JSON'\n" + json + "\nJSON"
	}
	body := fmt.Sprintf(`#!/bin/sh
case "$1 $2" in
  "pr list") %s
  ;;
  "run list") %s
  ;;
  *) echo "unexpected gh $*" >&2; exit 9 ;;
esac
`, answer(prJSON), answer(runJSON))
	path := filepath.Join(dir, "gh")
	err := os.WriteFile(path, []byte(body), 0o700) //nolint:gosec // G306 a fake gh to run
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// digestInput is what one digest run reads: the answers of the fake gh, the alert
// report (no file when it is empty) and the alert report's exit code.
type digestInput struct {
	prs          string
	runs         string
	alerts       string
	alertsStatus string
}

// digestPRs holds one Dependabot pull request open for 20 days and one open for two.
func digestPRs() string {
	old := time.Now().Add(-20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	recent := time.Now().Add(-2 * 24 * time.Hour).UTC().Format(time.RFC3339)
	return fmt.Sprintf(`[
	  {"number":11,"title":"Bump old","createdAt":%q,"url":"https://example.invalid/pull/11"},
	  {"number":12,"title":"Bump new","createdAt":%q,"url":"https://example.invalid/pull/12"}
	]`, old, recent)
}

const (
	digestRuns = `[{"conclusion":"success","status":"completed",` +
		`"url":"https://example.invalid/run/5"}]`
	digestAlerts = "Dependabot alerts: 1 open, 0 high or critical.\n" +
		"Code scanning alerts: 0 open, 0 high or critical.\n" +
		"Secret scan: the latest weekly run's result is success.\n"
)

// securityDigest runs report-security-digest.sh with in and returns the result and the
// Slack message it wrote.
func securityDigest(t *testing.T, in digestInput) (result, string) {
	t.Helper()
	bin := fakeGH(t, in.prs, in.runs)
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".github"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(workspace, ".github"), "vulnscan-accept.txt",
		"# comment\n\nGO-2024-2611 source reason one\n")
	scanDir := t.TempDir()
	if in.alerts != "" {
		writeFile(t, scanDir, "alerts.txt", in.alerts)
	}
	env := map[string]string{
		"PATH":             bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"REPOSITORY":       "permitio/terraform-provider-permit-io",
		"RUN_URL":          "https://example.invalid/run/1",
		"GITHUB_WORKSPACE": workspace,
		"SCAN_DIR":         scanDir,
	}
	if in.alertsStatus != "" {
		env["ALERTS_STATUS"] = in.alertsStatus
	}
	got := run(t, "", "report-security-digest.sh", env)
	return got, readOptional(t, filepath.Join(scanDir, "slack.txt"))
}

func TestSecurityDigestListsOnlyPullRequestsOpenAtLeastFourteenDays(t *testing.T) {
	got, slack := securityDigest(t, digestInput{
		prs: digestPRs(), runs: digestRuns, alerts: digestAlerts, alertsStatus: "0",
	})
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, slack, "*Dependabot pull requests:* 2 open; 1 open at least 14 days:")
	assertContains(t, slack, "|#11> Bump old")
	if strings.Contains(slack, "#12") {
		t.Errorf("digest lists a pull request open for two days:\n%s", slack)
	}
	assertContains(t, slack, "*Accepted vulnerabilities:* 1")
	assertContains(t, slack, "GO-2024-2611 source reason one")
	assertContains(t, slack, "*Last vulnerability scan:* success")
}

func TestSecurityDigestReportsTheAlertsAfterThePullRequests(t *testing.T) {
	got, slack := securityDigest(t, digestInput{
		prs: digestPRs(), runs: digestRuns, alerts: digestAlerts, alertsStatus: "0",
	})
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if first, _, _ := strings.Cut(slack, "\n"); first !=
		"Security digest for permitio/terraform-provider-permit-io." {
		t.Errorf("first line %q, want the plain headline", first)
	}
	assertContains(t, slack, "Bump old\n"+digestAlerts+"*Accepted vulnerabilities:*")
}

func TestSecurityDigestSaysAnAlertSourceWasNotRead(t *testing.T) {
	tests := map[string]digestInput{
		"a source that was not read": {
			prs: digestPRs(), runs: digestRuns, alertsStatus: "2",
			alerts: "Dependabot alerts: not read.\n",
		},
		"the alert report did not run": {prs: digestPRs(), runs: digestRuns},
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			got, slack := securityDigest(t, in)
			if got.code != 0 {
				t.Fatalf("exit %d, want 0: the workflow's last step fails the run", got.code)
			}
			first, _, _ := strings.Cut(slack, "\n")
			want := ":warning: Security digest for permitio/terraform-provider-permit-io. " +
				"An alert source could not be read, so this run fails."
			if first != want {
				t.Errorf("first line %q, want %q", first, want)
			}
			if in.alerts != "" {
				assertContains(t, slack, in.alerts)
			} else {
				assertContains(t, slack, "Security alerts: did not run.\n")
			}
		})
	}
}

// A list that gh cannot read still leaves a digest to post, with a line that says so.
func TestSecurityDigestWritesTheDigestWhenGHFails(t *testing.T) {
	tests := map[string]struct {
		in   digestInput
		want string
	}{
		"the pull requests": {
			in:   digestInput{prs: digestFail, runs: digestRuns, alertsStatus: "0"},
			want: "*Dependabot pull requests:* not read.\n",
		},
		"the latest vulnerability scan": {
			in:   digestInput{prs: digestPRs(), runs: digestFail, alertsStatus: "0"},
			want: "*Last vulnerability scan:* not read.\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, slack := securityDigest(t, tt.in)
			if got.code != 1 {
				t.Fatalf("exit %d, want 1", got.code)
			}
			assertContains(t, slack, tt.want)
			assertContains(t, slack, "<https://example.invalid/run/1|View the digest run>")
		})
	}
}

// Slack reads &, < and > as markup, so a pull request title cannot ping a channel or
// change a link.
func TestSecurityDigestEscapesPullRequestTitles(t *testing.T) {
	old := time.Now().Add(-20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	prs := fmt.Sprintf(`[{"number":11,"title":"Bump <!channel> & <https://x|y>",
	  "createdAt":%q,"url":"https://example.invalid/pull/11"}]`, old)
	got, slack := securityDigest(t, digestInput{prs: prs, runs: digestRuns, alertsStatus: "0"})
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, slack,
		"<https://example.invalid/pull/11|#11> Bump &lt;!channel&gt; &amp; &lt;https://x|y&gt;\n")
}

func TestSecurityDigestNeedsItsVariables(t *testing.T) {
	got := run(t, "", "report-security-digest.sh", map[string]string{
		"REPOSITORY": "permitio/x", "RUN_URL": "https://r", "SCAN_DIR": t.TempDir(),
	})
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stderr, "GITHUB_WORKSPACE is not set")
}
