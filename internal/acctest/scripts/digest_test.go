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

// fakeGH writes a gh that answers "pr list" with prJSON and "run list" with runJSON,
// and returns the directory to put first on PATH.
func fakeGH(t *testing.T, prJSON, runJSON string) string {
	t.Helper()
	dir := t.TempDir()
	body := fmt.Sprintf(`#!/bin/sh
case "$1 $2" in
  "pr list") cat <<'JSON'
%s
JSON
  ;;
  "run list") cat <<'JSON'
%s
JSON
  ;;
  *) echo "unexpected gh $*" >&2; exit 9 ;;
esac
`, prJSON, runJSON)
	// A fake gh, so it must be executable.
	err := os.WriteFile(filepath.Join(dir, "gh"), []byte(body), 0o700) //nolint:gosec // G306
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSecurityDigestListsOnlyPullRequestsOpenAtLeastFourteenDays(t *testing.T) {
	old := time.Now().Add(-20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	recent := time.Now().Add(-2 * 24 * time.Hour).UTC().Format(time.RFC3339)
	prs := fmt.Sprintf(`[
	  {"number":11,"title":"Bump old","createdAt":%q,"url":"https://example.invalid/pull/11"},
	  {"number":12,"title":"Bump new","createdAt":%q,"url":"https://example.invalid/pull/12"}
	]`, old, recent)
	runs := `[{"conclusion":"success","status":"completed","url":"https://example.invalid/run/5"}]`
	bin := fakeGH(t, prs, runs)

	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, ".github"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(workspace, ".github"), "vulnscan-accept.txt",
		"# comment\n\nGO-2024-2611 source reason one\n")
	scanDir := t.TempDir()

	got := run(t, "", "report-security-digest.sh", map[string]string{
		"PATH":             bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"REPOSITORY":       "permitio/terraform-provider-permit-io",
		"RUN_URL":          "https://example.invalid/run/1",
		"GITHUB_WORKSPACE": workspace,
		"SCAN_DIR":         scanDir,
	})
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	slack := readOptional(t, filepath.Join(scanDir, "slack.txt"))
	assertContains(t, slack, "2 open; 1 open at least 14 days:")
	assertContains(t, slack, "|#11> Bump old")
	if strings.Contains(slack, "#12") {
		t.Errorf("digest lists a pull request open for two days:\n%s", slack)
	}
	assertContains(t, slack, "*Accepted vulnerabilities:* 1")
	assertContains(t, slack, "GO-2024-2611 source reason one")
	assertContains(t, slack, "*Last vulnerability scan:* success")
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
