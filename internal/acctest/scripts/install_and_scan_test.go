//go:build unix

package scripts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tarGz returns a gzipped tar archive holding one executable file, name, with content.
func tarGz(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	header := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestInstallToolInstallsOnlyTheArchiveThatMatchesItsChecksum(t *testing.T) {
	archive := tarGz(t, "tool", "#!/bin/sh\necho tool\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool.tar.gz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	url := server.URL + "/tool.tar.gz"

	dir := t.TempDir()
	got := run(t, "", "report-install-tool.sh", nil, url, sha256Hex(archive), "tool", dir)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if content := readOptional(t, filepath.Join(dir, "tool")); content != "#!/bin/sh\necho tool\n" {
		t.Errorf("installed %q, want the archive's tool", content)
	}

	wrong := t.TempDir()
	got = run(t, "", "report-install-tool.sh", nil, url, strings.Repeat("0", 64), "tool", wrong)
	if got.code != 1 {
		t.Fatalf("wrong checksum: exit %d, want 1", got.code)
	}
	if _, err := os.Stat(filepath.Join(wrong, "tool")); err == nil {
		t.Errorf("a binary from an archive with the wrong checksum was unpacked")
	}
}

func TestInstallToolExits2WhenItCannotInstall(t *testing.T) {
	archive := tarGz(t, "other", "unrelated\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool.tar.gz" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	tests := map[string]struct {
		args []string
		want string
	}{
		"not found": {
			args: []string{server.URL + "/missing/tool.tar.gz", sha256Hex(archive), "tool"},
			want: "Could not download",
		},
		"binary not in the archive": {
			args: []string{server.URL + "/tool.tar.gz", sha256Hex(archive), "tool"},
			want: "is not in",
		},
		"checksum not a SHA-256": {
			args: []string{server.URL + "/tool.tar.gz", "not-hex", "tool"},
			want: "64 lowercase hex digits",
		},
		"usage": {args: []string{"only-one"}, want: ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			args := append(tt.args, dir)
			if len(tt.args) == 1 {
				args = tt.args
			}
			got := run(t, "", "report-install-tool.sh", nil, args...)
			if got.code != 2 {
				t.Fatalf("exit %d, want 2", got.code)
			}
			if tt.want != "" {
				assertContains(t, got.stdout, tt.want)
			}
		})
	}
}

// fakeScanner writes an executable named name to dir that runs body, and returns its
// path. The scan report runs it as the scanner.
func fakeScanner(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\n" + body
	// A fake scanner, so it must be executable.
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // G306
		t.Fatal(err)
	}
	return path
}

// fakeGitleaks writes the report named by --report-path from sarif, then exits status.
func fakeGitleaks(t *testing.T, dir, sarif string, status int) string {
	t.Helper()
	body := fmt.Sprintf(`report=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--report-path" ]; then report="$2"; fi
  shift
done
cp %q "$report"
exit %d
`, sarif, status)
	return fakeScanner(t, dir, "gitleaks", body)
}

// fakeTruffleHog prints the results in jsonFile, then exits status.
func fakeTruffleHog(t *testing.T, dir, jsonFile string, status int) string {
	t.Helper()
	return fakeScanner(t, dir, "trufflehog", fmt.Sprintf("cat %q\nexit %d\n", jsonFile, status))
}

// sarifWith returns a SARIF file with n results.
func sarifWith(t *testing.T, dir string, n int) string {
	t.Helper()
	results := strings.Repeat(`{"ruleId":"generic-api-key"},`, n)
	results = strings.TrimSuffix(results, ",")
	return writeFile(t, dir, "fixture.sarif", `{"runs":[{"results":[`+results+`]}]}`)
}

// verifiedSecret is one result as TruffleHog prints it with --json.
const verifiedSecret = `{"DetectorName":"AWS","Verified":true,"Redacted":"AKIA****",` +
	`"SourceMetadata":{"Data":{"Git":{"commit":"abc123","file":"docs/example.md","line":7}}}}`

// secretScan runs the secret scan report with fake scanners and returns the result,
// the status it wrote and the Slack message.
func secretScan(t *testing.T, sarifFindings int, gitleaksStatus int,
	json string, trufflehogStatus int) (result, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	jsonFile := writeFile(t, dir, "fixture.json", json)
	gitleaks := fakeGitleaks(t, dir, sarifWith(t, dir, sarifFindings), gitleaksStatus)
	trufflehog := fakeTruffleHog(t, dir, jsonFile, trufflehogStatus)
	got := run(t, "", "report-secret-scan.sh", map[string]string{
		"GITLEAKS":            gitleaks,
		"TRUFFLEHOG":          trufflehog,
		"GITHUB_WORKSPACE":    dir,
		"REPOSITORY":          "permitio/terraform-provider-permit-io",
		"RUN_URL":             "https://example.invalid/run/1",
		"SCAN_DIR":            dir,
		"GITHUB_OUTPUT":       filepath.Join(dir, "output"),
		"GITHUB_STEP_SUMMARY": filepath.Join(dir, "summary"),
	})
	return got, readOptional(t, filepath.Join(dir, "output")),
		readOptional(t, filepath.Join(dir, "findings.txt")),
		readOptional(t, filepath.Join(dir, "slack.txt"))
}

func TestSecretScanPassesWhenNothingIsFound(t *testing.T) {
	got, output, findings, slack := secretScan(t, 0, 0, "", 0)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, output, "status=0")
	if findings != "" {
		t.Errorf("findings %q, want none", findings)
	}
	assertContains(t, slack, ":white_check_mark:")
	assertContains(t, slack, "gitleaks: 0 findings")
	assertContains(t, slack, "TruffleHog: 0 verified secrets")
}

func TestSecretScanReportsGitleaksFindingsWithoutFailing(t *testing.T) {
	got, output, _, slack := secretScan(t, 2, 0, "", 0)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	assertContains(t, output, "status=0")
	assertContains(t, slack, ":rotating_light:")
	assertContains(t, slack, "gitleaks: 2 findings")
}

func TestSecretScanFailsOnAVerifiedSecret(t *testing.T) {
	got, output, findings, slack := secretScan(t, 1, 0, verifiedSecret+"\n", 183)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0: the step records the status for the fail step", got.code)
	}
	assertContains(t, output, "status=1")
	assertContains(t, findings, "AWS abc123 docs/example.md 7 AKIA****")
	assertContains(t, slack, ":rotating_light:")
	assertContains(t, slack, "TruffleHog: 1 verified secrets")
}

func TestSecretScanReportsAScanThatDidNotComplete(t *testing.T) {
	tests := map[string]struct {
		gitleaksStatus   int
		trufflehogStatus int
		want             string
	}{
		"gitleaks failed": {
			gitleaksStatus: 1, trufflehogStatus: 0, want: "gitleaks: did not complete.",
		},
		"trufflehog failed": {
			gitleaksStatus: 0, trufflehogStatus: 2, want: "TruffleHog: did not complete.",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, output, _, slack := secretScan(t, 0, tt.gitleaksStatus, "", tt.trufflehogStatus)
			if got.code != 0 {
				t.Fatalf("exit %d, want 0", got.code)
			}
			assertContains(t, output, "status=2")
			assertContains(t, slack, ":warning:")
			assertContains(t, slack, tt.want)
		})
	}
}

func TestSecretScanNeedsItsScanners(t *testing.T) {
	got := run(t, "", "report-secret-scan.sh", map[string]string{"SCAN_DIR": t.TempDir()})
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stderr, "GITLEAKS is not set")
}
