//go:build unix

package scripts

import (
	"os"
	"path/filepath"
	"testing"
)

const alertsScript = "report-security-alerts.sh"

// alertsFixtures are the JSON answers of the fake gh to the three requests the script
// makes. The value "fail" makes the fake exit 1 for that request instead.
type alertsFixtures struct {
	dependabot  string
	codeScan    string
	secretScans string
}

// The fixtures hold the three kinds of answer the script reads: one critical and one high
// Dependabot alert and one medium, one high code scanning alert, one gitleaks alert without
// a severity and one CodeQL alert without a severity, and the latest weekly secret scan.
var alertsAnswers = alertsFixtures{
	dependabot: `[
  {"security_advisory": {"severity": "critical"},
   "security_vulnerability": {"package": {"name": "golang.org/x/net"}},
   "html_url": "https://example.invalid/alerts/1"},
  {"security_advisory": {"severity": "high"},
   "security_vulnerability": {"package": {"name": "github.com/example/lib"}},
   "html_url": "https://example.invalid/alerts/2"},
  {"security_advisory": {"severity": "medium"},
   "security_vulnerability": {"package": {"name": "github.com/example/other"}},
   "html_url": "https://example.invalid/alerts/3"}
]`,
	codeScan: `[
  {"rule": {"id": "go/sql-injection", "security_severity_level": "high"},
   "html_url": "https://example.invalid/code/1"},
  {"rule": {"id": "go/unused"}, "html_url": "https://example.invalid/code/2"},
  {"rule": {"id": "generic-api-key"}, "tool": {"name": "gitleaks"},
   "html_url": "https://example.invalid/code/3"}
]`,
	secretScans: `[{"conclusion": "failure", "status": "completed",
  "url": "https://example.invalid/runs/9"}]`,
}

// alertsGH writes a fake gh that answers the script's requests from the fixture files
// it names in the environment, and returns the environment that runs the script with it.
func alertsGH(t *testing.T, fixtures alertsFixtures) map[string]string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
set -eu
case "$*" in
  *dependabot/alerts*) fixture=$GH_DEPENDABOT ;;
  *code-scanning/alerts*) fixture=$GH_CODE_SCANNING ;;
  "run list "*) fixture=$GH_SECRET_SCANS ;;
  *) echo "unexpected gh $*" >&2; exit 9 ;;
esac
if [ "$fixture" = fail ]; then echo "gh: request failed" >&2; exit 1; fi
filter=""
prev=""
for arg in "$@"; do
  if [ "$prev" = --jq ]; then filter=$arg; fi
  prev=$arg
done
if [ -n "$filter" ]; then jq -r "$filter" "$fixture"; else cat "$fixture"; fi
`
	path := filepath.Join(dir, "gh")
	err := os.WriteFile(path, []byte(script), 0o700) //nolint:gosec // G306 a fake gh to run
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"PATH":             dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GH_DEPENDABOT":    fixture(t, dir, "dependabot.json", fixtures.dependabot),
		"GH_CODE_SCANNING": fixture(t, dir, "code-scanning.json", fixtures.codeScan),
		"GH_SECRET_SCANS":  fixture(t, dir, "secret-scans.json", fixtures.secretScans),
		"REPOSITORY":       "permitio/terraform-provider-permit-io",
		"SCAN_DIR":         t.TempDir(),
	}
}

// fixture returns the path of a fixture file holding content, or "fail" for the value
// that makes the fake gh fail that request.
func fixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	if content == "fail" {
		return content
	}
	return writeFile(t, dir, name, content)
}

// alertsReport runs report-security-alerts.sh with env and returns the result and the
// report it wrote.
func alertsReport(t *testing.T, env map[string]string) (result, string) {
	t.Helper()
	got := run(t, "", alertsScript, env)
	return got, readOptional(t, filepath.Join(env["SCAN_DIR"], "alerts.txt"))
}

func TestSecurityAlertsCountsOpenAlertsAndListsHighAndCritical(t *testing.T) {
	env := alertsGH(t, alertsAnswers)
	got, report := alertsReport(t, env)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, report, "Dependabot alerts: 3 open, 2 high or critical.\n"+
		"  critical golang.org/x/net https://example.invalid/alerts/1\n"+
		"  high github.com/example/lib https://example.invalid/alerts/2\n")
	assertContains(t, report, "Code scanning alerts: 3 open, 2 high or critical.\n"+
		"  high go/sql-injection https://example.invalid/code/1\n"+
		"  high generic-api-key https://example.invalid/code/3\n")
	assertContains(t, report, "Secret scan: the latest weekly run's result is failure, "+
		"<https://example.invalid/runs/9|View the run>. GitHub's own secret scanning alerts "+
		"are not read.")
}

func TestSecurityAlertsReportsAnInProgressSecretScan(t *testing.T) {
	fixtures := alertsAnswers
	fixtures.secretScans = `[{"conclusion": "", "status": "in_progress",
  "url": "https://example.invalid/runs/10"}]`
	got, report := alertsReport(t, alertsGH(t, fixtures))
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, report, "Secret scan: the latest weekly run's result is in_progress, "+
		"<https://example.invalid/runs/10|View the run>.")
}

func TestSecurityAlertsReportsNoOpenAlerts(t *testing.T) {
	env := alertsGH(t, alertsFixtures{dependabot: `[]`, codeScan: `[]`, secretScans: `[]`})
	got, report := alertsReport(t, env)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, report, "Dependabot alerts: 0 open, 0 high or critical.\n")
	assertContains(t, report, "Code scanning alerts: 0 open, 0 high or critical.\n")
	assertContains(t, report, "Secret scan: the latest weekly run's result is no runs.")
}

func TestSecurityAlertsReportsAnUnreadAlertSource(t *testing.T) {
	fixtures := alertsAnswers
	fixtures.codeScan = "fail"
	got, report := alertsReport(t, alertsGH(t, fixtures))
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, report, "Code scanning alerts: not read.\n")
	assertContains(t, report, "Dependabot alerts: 3 open, 2 high or critical.")
}

func TestSecurityAlertsReportsAnUnreadSecretScan(t *testing.T) {
	fixtures := alertsAnswers
	fixtures.secretScans = "fail"
	got, report := alertsReport(t, alertsGH(t, fixtures))
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, report, "Secret scan: the latest weekly run was not read.")
}

// The report goes to Slack, which reads &, < and > as markup, so a package name or a
// rule ID from the API cannot ping a channel or change a link.
func TestSecurityAlertsEscapesTheDetailsFromTheAPI(t *testing.T) {
	fixtures := alertsAnswers
	fixtures.dependabot = `[{"security_advisory": {"severity": "critical"},
  "security_vulnerability": {"package": {"name": "a&b<c>"}},
  "html_url": "https://example.invalid/alerts/1"}]`
	fixtures.codeScan = `[{"rule": {"id": "<!channel> & <https://x|y>"},
  "tool": {"name": "gitleaks"}, "html_url": "https://example.invalid/code/1"}]`
	got, report := alertsReport(t, alertsGH(t, fixtures))
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, report,
		"  critical a&amp;b&lt;c&gt; https://example.invalid/alerts/1\n")
	assertContains(t, report,
		"  high &lt;!channel&gt; &amp; &lt;https://x|y&gt; https://example.invalid/code/1\n")
}

func TestSecurityAlertsNeedsItsVariables(t *testing.T) {
	env := alertsGH(t, alertsAnswers)
	delete(env, "REPOSITORY")
	got := run(t, "", alertsScript, env)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stderr, "REPOSITORY is not set")
}
