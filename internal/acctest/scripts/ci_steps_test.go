//go:build unix

package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stubCommands writes each named stub into a directory of its own and returns it, for
// the PATH the script runs with. A stub is a bash script body run in place of the command.
func stubCommands(t *testing.T, stubs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range stubs {
		path := filepath.Join(dir, name)
		//nolint:gosec // G306 a stub the script runs
		if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\n"+body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runWithPath runs a script like run, with dir first on PATH.
func runWithPath(t *testing.T, dir, pathDir, script string, env map[string]string) result {
	t.Helper()
	env["PATH"] = pathDir + string(os.PathListSeparator) + os.Getenv("PATH")
	return run(t, dir, script, env)
}

// gitRepo returns a repository whose files are the given paths, each with its content,
// committed on main.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	steps := [][]string{{"init", "--quiet", "-b", "main"}, {"add", "-A"}, {
		"-c", "user.name=test", "-c", "user.email=test@example.com",
		"commit", "--quiet", "-m", "fixture",
	}}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range steps {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestCheckGeneratedFilesPassesOnACommittedTreeWithEnoughPages(t *testing.T) {
	dir := gitRepo(t, map[string]string{"docs/resources/a.md": "a\n", "docs/data-sources/b.md": "b\n"})
	got := run(t, dir, "ci-check-generated-files.sh", map[string]string{"MIN_DOCS": "2"})
	if got.code != 0 {
		t.Fatalf("exit %d, want 0; output:\n%s%s", got.code, got.stdout, got.stderr)
	}
	assertContains(t, got.stdout, "Generated files match the commit; 2 doc pages.")
}

func TestCheckGeneratedFilesFailsWhenTheTreeDiffers(t *testing.T) {
	dir := gitRepo(t, map[string]string{"docs/resources/a.md": "a\n"})
	page := filepath.Join(dir, "docs/resources/a.md")
	if err := os.WriteFile(page, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := run(t, dir, "ci-check-generated-files.sh", map[string]string{"MIN_DOCS": "1"})
	if got.code != 1 {
		t.Fatalf("exit %d, want 1", got.code)
	}
	assertContains(t, got.stdout+got.stderr, "Generated files differ from the commit.")
}

func TestCheckGeneratedFilesFailsOnTooFewPages(t *testing.T) {
	dir := gitRepo(t, map[string]string{"docs/resources/a.md": "a\n"})
	got := run(t, dir, "ci-check-generated-files.sh", map[string]string{"MIN_DOCS": "2"})
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stdout+got.stderr, "1 doc pages, expected at least 2.")
}

func TestCheckGeneratedFilesNeedsANumericMinimum(t *testing.T) {
	for _, value := range []string{"", "nineteen"} {
		got := run(t, t.TempDir(), "ci-check-generated-files.sh", map[string]string{"MIN_DOCS": value})
		if got.code != 2 {
			t.Fatalf("MIN_DOCS=%q: exit %d, want 2", value, got.code)
		}
	}
}

// goStub stands in for go: "go tool tfplugindocs validate" exits with STUB_VALIDATE, and
// "go build -o <path>" writes a tfplugindocs that exits with STUB_PAGES.
const goStub = `if [[ $1 == build ]]; then
  printf '#!/usr/bin/env bash\nexit "${STUB_PAGES:-0}"\n' >"$3"
  chmod +x "$3"
  exit 0
fi
exit "${STUB_VALIDATE:-0}"
`

func docsRepo(t *testing.T) string {
	t.Helper()
	return gitRepo(t, map[string]string{
		"templates/index.md.tmpl": "template\n",
		"docs/index.md":           "index\n",
	})
}

// TestValidateDocPages runs the doc page check with a tfplugindocs that accepts
// the templates and the pages, then with one that rejects the templates, and then
// with one that rejects the pages, and checks that only the first passes.
func TestValidateDocPages(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantPass bool
	}{
		{name: "both validate", env: map[string]string{}, wantPass: true},
		{name: "templates rejected", env: map[string]string{"STUB_VALIDATE": "1"}},
		{name: "pages rejected", env: map[string]string{"STUB_PAGES": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bin := stubCommands(t, map[string]string{"go": goStub})
			got := runWithPath(t, docsRepo(t), bin, "ci-validate-doc-pages.sh", tt.env)
			if tt.wantPass && got.code != 0 {
				t.Fatalf("exit %d, want 0; stderr:\n%s", got.code, got.stderr)
			}
			if !tt.wantPass && got.code == 0 {
				t.Fatalf("exit 0 with the %s, want a failure", tt.name)
			}
		})
	}
}

func TestValidateDocPagesNeedsTheIndexPage(t *testing.T) {
	dir := gitRepo(t, map[string]string{"templates/index.md.tmpl": "template\n"})
	bin := stubCommands(t, map[string]string{"go": goStub})
	got := runWithPath(t, dir, bin, "ci-validate-doc-pages.sh", map[string]string{})
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stdout+got.stderr, "No docs/index.md to validate.")
}

// pythonStub prints a unittest log with STUB_RAN tests, or none when STUB_RAN is empty,
// and exits with STUB_STATUS.
const pythonStub = `if [[ -n ${STUB_RAN:-} ]]; then
  echo "Ran ${STUB_RAN} tests in 0.01s"
fi
echo "OK"
exit "${STUB_STATUS:-0}"
`

func TestRunSkillTestsNeedsANumericMinimum(t *testing.T) {
	for name, value := range map[string]string{"empty": "", "not a number": "thirty"} {
		t.Run(name, func(t *testing.T) {
			bin := stubCommands(t, map[string]string{"python": pythonStub})
			got := runWithPath(t, t.TempDir(), bin, "ci-run-skill-tests.sh", map[string]string{
				"MIN_TESTS": value, "STUB_RAN": "1",
			})
			if got.code != 2 {
				t.Fatalf("exit %d, want 2; stdout:\n%s", got.code, got.stdout)
			}
			assertContains(t, got.stdout+got.stderr, "MIN_TESTS is not a number")
		})
	}
}

func TestRunSkillTests(t *testing.T) {
	cases := map[string]struct {
		env      map[string]string
		wantCode int
		wantOut  string
	}{
		"enough tests pass": {
			env:      map[string]string{"STUB_RAN": "35"},
			wantCode: 0, wantOut: "35 skill tests passed.",
		},
		"fewer tests than the minimum": {
			env:      map[string]string{"STUB_RAN": "34"},
			wantCode: 1, wantOut: "34 tests ran, expected at least 35.",
		},
		"a test fails": {
			env:      map[string]string{"STUB_RAN": "35", "STUB_STATUS": "1"},
			wantCode: 1,
		},
		"no tests ran": {
			env:      map[string]string{},
			wantCode: 2, wantOut: "No skill test ran.",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			bin := stubCommands(t, map[string]string{"python": pythonStub})
			tc.env["MIN_TESTS"] = "35"
			got := runWithPath(t, t.TempDir(), bin, "ci-run-skill-tests.sh", tc.env)
			if got.code != tc.wantCode {
				t.Fatalf("exit %d, want %d; stdout:\n%s", got.code, tc.wantCode, got.stdout)
			}
			if tc.wantOut != "" {
				assertContains(t, got.stdout+got.stderr, tc.wantOut)
			}
		})
	}
}

// releaseStubs fakes curl and gpg: curl prints a key list and exits with STUB_CURL. gpg
// imports the key and exits with STUB_GPG; when it verifies, it prints a VALIDSIG line
// for RELEASE_KEY_FINGERPRINT, as gpg does for a good signature by that key.
func releaseStubs(t *testing.T) string {
	t.Helper()
	keys := `{"data":[{"attributes":{"ascii-armor":"KEY"}}]}`
	gpg := `case " $* " in
*" --verify "*)
  echo "[GNUPG:] VALIDSIG 0 0 0 0 0 0 0 0 0 ${RELEASE_KEY_FINGERPRINT}"
  exit 0
  ;;
esac
cat >/dev/null
exit "${STUB_GPG:-0}"
`
	return stubCommands(t, map[string]string{
		"curl": fmt.Sprintf("echo '%s'\nexit \"${STUB_CURL:-0}\"\n", keys),
		"gpg":  gpg,
	})
}

func TestVerifyLatestReleaseSignaturePassesOnAGoodSignature(t *testing.T) {
	bin := releaseStubs(t)
	env, output := verifyEnv(t, releaseDir(t, true), map[string]string{})
	got := runWithPath(t, t.TempDir(), bin, "ci-verify-latest-release-signature.sh", env)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0; stdout:\n%s", got.code, got.stdout)
	}
	if status := readStatus(t, output); status != "status=0" {
		t.Errorf("output %q, want status=0", status)
	}
}

func TestVerifyLatestReleaseSignatureNeedsTheRunnerTemp(t *testing.T) {
	env, _ := verifyEnv(t, releaseDir(t, true), map[string]string{})
	delete(env, "RUNNER_TEMP")
	got := run(t, t.TempDir(), "ci-verify-latest-release-signature.sh", env)
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
	assertContains(t, got.stdout+got.stderr, "RUNNER_TEMP is not set")
}

// releaseDir returns a RUNNER_TEMP holding a release checksums file, with a signature
// when signed is set.
func releaseDir(t *testing.T, signed bool) string {
	t.Helper()
	files := map[string]string{"release/x_1.0.0_SHA256SUMS": "sums\n"}
	if signed {
		files["release/x_1.0.0_SHA256SUMS.sig"] = "sig\n"
	}
	dir := t.TempDir()
	writeTree(t, dir, files)
	return dir
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// verifyEnv is the environment of the signature step, with the step output file.
func verifyEnv(
	t *testing.T, runnerTemp string, extra map[string]string,
) (map[string]string, string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), "output")
	env := map[string]string{
		"RUNNER_TEMP":             runnerTemp,
		"GITHUB_OUTPUT":           output,
		"RELEASE_KEY_FINGERPRINT": strings.Repeat("0", 40),
	}
	for name, value := range extra {
		env[name] = value
	}
	return env, output
}

func readStatus(t *testing.T, output string) string {
	t.Helper()
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestVerifyLatestReleaseSignatureReportsAFailedImport(t *testing.T) {
	bin := releaseStubs(t)
	env, output := verifyEnv(t, releaseDir(t, true), map[string]string{"STUB_CURL": "1"})
	got := runWithPath(t, t.TempDir(), bin, "ci-verify-latest-release-signature.sh", env)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0: the step reports the status through its output", got.code)
	}
	if status := readStatus(t, output); status != "status=2" {
		t.Errorf("output %q, want status=2", status)
	}
	assertContains(t, got.stdout+got.stderr, "Could not import the release keys")
}

func TestVerifyLatestReleaseSignatureReportsAGPGImportFailure(t *testing.T) {
	bin := releaseStubs(t)
	env, output := verifyEnv(t, releaseDir(t, true), map[string]string{"STUB_GPG": "2"})
	got := runWithPath(t, t.TempDir(), bin, "ci-verify-latest-release-signature.sh", env)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if status := readStatus(t, output); status != "status=2" {
		t.Errorf("output %q, want status=2", status)
	}
}

func TestVerifyLatestReleaseSignatureReportsAMissingSignature(t *testing.T) {
	bin := releaseStubs(t)
	env, output := verifyEnv(t, releaseDir(t, false), map[string]string{})
	got := runWithPath(t, t.TempDir(), bin, "ci-verify-latest-release-signature.sh", env)
	if got.code != 0 {
		t.Fatalf("exit %d, want 0", got.code)
	}
	if status := readStatus(t, output); status != "status=1" {
		t.Errorf("output %q, want status=1", status)
	}
}

func TestVerifyLatestReleaseSignatureNeedsTheOutputFile(t *testing.T) {
	env, _ := verifyEnv(t, releaseDir(t, true), map[string]string{})
	delete(env, "GITHUB_OUTPUT")
	got := run(t, t.TempDir(), "ci-verify-latest-release-signature.sh", env)
	if got.code != 2 {
		t.Fatalf("exit %d, want 2", got.code)
	}
}
