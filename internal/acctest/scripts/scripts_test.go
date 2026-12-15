//go:build unix

package scripts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// scriptDir is the directory of the scripts, relative to this package.
const scriptDir = "../../../.github/scripts"

// tokenPattern matches the start of a stop-commands block and captures its token.
var tokenPattern = regexp.MustCompile(`(?m)^::stop-commands::([0-9a-f]{32})$`)

// result is what a script wrote and the code it exited with.
type result struct {
	stdout string
	stderr string
	code   int
}

// run runs a script from dir, or from the test's directory when dir is empty, with
// exactly the environment in env and the PATH of the test. The workflows give the
// scripts only the variables they name, so no other variable is set here.
func run(t *testing.T, dir, script string, env map[string]string, args ...string) result {
	t.Helper()
	cmd := exec.Command(filepath.Join(scriptPath(t), script), args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	code := 0
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v", script, err)
	}
	t.Logf("%s exit %d\nstdout:\n%s\nstderr:\n%s", script, code, stdout.String(), stderr.String())
	return result{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

// scriptPath returns the absolute path of the scripts directory.
func scriptPath(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(scriptDir)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeFile writes content to name in dir and returns the path.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// tokenOf returns the token of the stop-commands block that stdout starts.
func tokenOf(t *testing.T, stdout string) string {
	t.Helper()
	match := tokenPattern.FindStringSubmatch(stdout)
	if match == nil {
		t.Fatalf("stdout has no stop-commands block:\n%s", stdout)
	}
	return match[1]
}

func TestPrintGuardedWrapsEachFileInStopCommands(t *testing.T) {
	dir := t.TempDir()
	first := writeFile(t, dir, "first.txt", "::error title=planted::from the report\n")
	second := writeFile(t, dir, "second.txt", "second file\n")
	got := run(t, "", "report-print-guarded.sh", nil, first, second)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	token := tokenOf(t, got.stdout)
	want := fmt.Sprintf("::stop-commands::%s\n::error title=planted::from the report\n"+
		"second file\n::%s::\n", token, token)
	if got.stdout != want {
		t.Errorf("stdout %q, want %q", got.stdout, want)
	}
}

func TestPrintGuardedResumesCommandsWhenAFileIsMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.txt")
	got := run(t, "", "report-print-guarded.sh", nil, missing)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	token := tokenOf(t, got.stdout)
	if !strings.HasSuffix(got.stdout, fmt.Sprintf("::%s::\n", token)) {
		t.Errorf("stdout does not end by resuming commands:\n%s", got.stdout)
	}
}

// TestScriptsExit2WithoutTheirArgument runs each script that takes a file or a
// command without it, and checks that it exits 2.
func TestScriptsExit2WithoutTheirArgument(t *testing.T) {
	for _, script := range []string{
		"report-print-guarded.sh", "report-run-guarded.sh",
	} {
		t.Run(script, func(t *testing.T) {
			got := run(t, "", script, nil)
			if got.code != 2 {
				t.Fatalf("exit %d, want 2", got.code)
			}
		})
	}
}

func TestRunGuardedKeepsTheCommandsExitCodeAndGuardsItsOutput(t *testing.T) {
	got := run(t, "", "report-run-guarded.sh", nil,
		"sh", "-c", "echo '::warning::planted'; echo plain; exit 3")
	if got.code != 3 {
		t.Fatalf("exit %d, want 3", got.code)
	}
	token := tokenOf(t, got.stdout)
	want := fmt.Sprintf("::stop-commands::%s\n::warning::planted\nplain\n::%s::\n", token, token)
	if got.stdout != want {
		t.Errorf("stdout %q, want %q", got.stdout, want)
	}
}

// assertContains fails the test when text does not contain want.
func assertContains(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("text does not contain %q:\n%s", want, text)
	}
}

// slackServer answers each post with status and body, and sends the text of each
// posted message to the channel it returns.
func slackServer(t *testing.T, status int, body string) (*httptest.Server, chan string) {
	t.Helper()
	posted := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the post: %v", err)
		}
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			t.Errorf("the post is not a JSON object with text: %v", err)
		}
		posted <- payload.Text
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, posted
}

func TestPostSlackSendsTheFileAsText(t *testing.T) {
	server, posted := slackServer(t, http.StatusOK, "ok")
	file := writeFile(t, t.TempDir(), "slack.txt", "line one\nline two\n")
	got := run(t, "", "report-post-slack.sh",
		map[string]string{"SLACK_WEBHOOK_URL": server.URL + "/hook"}, file)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if text := <-posted; text != "line one\nline two\n" {
		t.Errorf("posted text %q, want the file's text", text)
	}
	assertContains(t, got.stdout, "Posted the message to Slack.")
}

func TestPostSlackFailsWhenSlackDoesNotAnswerOK(t *testing.T) {
	server, _ := slackServer(t, http.StatusOK, "invalid_token")
	file := writeFile(t, t.TempDir(), "slack.txt", "message\n")
	got := run(t, "", "report-post-slack.sh",
		map[string]string{"SLACK_WEBHOOK_URL": server.URL + "/hook"}, file)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stdout, "::error title=Slack::Slack did not accept the message")
	assertContains(t, got.stdout, "'invalid_token'")
}

func TestPostSlackFailsWhenTheRequestFails(t *testing.T) {
	server, _ := slackServer(t, http.StatusBadRequest, "no_service")
	file := writeFile(t, t.TempDir(), "slack.txt", "message\n")
	got := run(t, "", "report-post-slack.sh",
		map[string]string{"SLACK_WEBHOOK_URL": server.URL + "/hook"}, file)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stdout, "::error title=Slack::")
}

func TestPostSlackNamesTheSecretWhenTheURLIsEmpty(t *testing.T) {
	file := writeFile(t, t.TempDir(), "slack.txt", "message\n")
	got := run(t, "", "report-post-slack.sh",
		map[string]string{"SLACK_WEBHOOK_URL": "", "SECRET_NAME": "SECURITY_SLACK_WEBHOOK_URL"},
		file)
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stdout, "SECURITY_SLACK_WEBHOOK_URL is not set")
}

func TestPostSlackNeedsAFile(t *testing.T) {
	got := run(t, "", "report-post-slack.sh", nil, filepath.Join(t.TempDir(), "missing"))
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
}

func TestInstallGoReleaserNeedsTheToolVersionsFile(t *testing.T) {
	// The script reads .tool-versions from its working directory, which has none.
	dir := t.TempDir()
	got := run(t, dir, "install-goreleaser.sh", nil, filepath.Join(dir, "bin"))
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stdout, "GoReleaser is not installed")
}

// gpgHome makes a GnuPG home with one signing key without a passphrase, and returns
// its directory and the key's fingerprint. The directory is short, since gpg-agent's
// socket path must fit in a Unix socket address.
func gpgHome(t *testing.T) (string, string) {
	t.Helper()
	// t.TempDir paths are too long for the gpg-agent socket, so this home is short.
	home, err := os.MkdirTemp("", "gpg") //nolint:usetesting // see the comment above
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	// gpg needs to search its home, so the owner gets x as well as rw.
	if err := os.Chmod(home, 0o700); err != nil { //nolint:gosec // G302
		t.Fatal(err)
	}
	gpg := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("gpg", append([]string{"--batch", "--homedir", home}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("gpg %v: %v\n%s", args, err, out)
		}
		return out
	}
	gpg("--passphrase", "", "--pinentry-mode", "loopback", "--quick-gen-key",
		"Test Signer <signer@example.invalid>", "ed25519", "sign", "never")
	for _, line := range strings.Split(string(gpg("--with-colons", "--list-keys")), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) > 9 && fields[0] == "fpr" {
			return home, fields[9]
		}
	}
	t.Fatal("gpg listed no fingerprint for the test key")
	return "", ""
}

func TestVerifyReleaseSignature(t *testing.T) {
	home, fingerprint := gpgHome(t)
	dir := t.TempDir()
	sums := writeFile(t, dir, "terraform-provider-permit-io_1.0.0_SHA256SUMS",
		"abc123  terraform-provider-permit-io_1.0.0_linux_amd64.zip\n")
	sig := sums + ".sig"
	cmd := exec.Command("gpg", "--batch", "--homedir", home, "--yes", "--detach-sign",
		"--output", sig, sums)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sign: %v\n%s", err, out)
	}
	otherFingerprint := strings.Repeat("0", 40)

	tampered := writeFile(t, dir, "tampered_SHA256SUMS", "tampered\n")
	if err := os.Link(sig, tampered+".sig"); err != nil {
		t.Fatal(err)
	}

	tests := map[string]struct {
		fingerprint string
		sums, sig   string
		wantCode    int
		wantOut     string
	}{
		"signed by the release key": {
			fingerprint: fingerprint, sums: sums, sig: sig, wantCode: 0,
			wantOut: "Good signature",
		},
		"signed by another key": {
			fingerprint: otherFingerprint, sums: sums, sig: sig, wantCode: 1,
			wantOut: "does not verify with the release key",
		},
		"checksums changed after signing": {
			fingerprint: fingerprint, sums: tampered, sig: tampered + ".sig", wantCode: 1,
			wantOut: "does not verify with the release key",
		},
		"no signature": {
			fingerprint: fingerprint, sums: sums, sig: filepath.Join(dir, "missing.sig"),
			wantCode: 1, wantOut: "is missing",
		},
		"a fingerprint that is not 40 hex digits": {
			fingerprint: "0EB5", sums: sums, sig: sig, wantCode: 2,
			wantOut: "is not a 40-digit fingerprint",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := run(t, "", "report-verify-release-signature.sh", map[string]string{
				"GNUPGHOME":               home,
				"RELEASE_KEY_FINGERPRINT": tt.fingerprint,
			}, tt.sums, tt.sig)
			if got.code != tt.wantCode {
				t.Fatalf("exit %d, want %d", got.code, tt.wantCode)
			}
			assertContains(t, got.stdout+got.stderr, tt.wantOut)
		})
	}
}

func TestVerifyReleaseSignatureNeedsTheChecksumsFile(t *testing.T) {
	got := run(t, "", "report-verify-release-signature.sh", map[string]string{
		"RELEASE_KEY_FINGERPRINT": strings.Repeat("0", 40),
	}, filepath.Join(t.TempDir(), "missing"), "sig")
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
}
