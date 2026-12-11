//go:build linux

package ciscripts

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitCommit makes a commit in the repository at dir and returns its full SHA.
func gitCommit(t *testing.T, dir, file string) string {
	t.Helper()
	writeFiles(t, dir, map[string]string{file: file + "\n"})
	gitIn(t, dir, "add", file)
	gitIn(t, dir, "-c", "user.name=CI test", "-c", "user.email=ci-test@example.invalid",
		"commit", "-q", "-m", "add "+file)
	return strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD"))
}

// gitIn runs git in dir and returns its standard output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// zeroSHA is the commit a push names as the old tip of a new ref.
const zeroSHA = "0000000000000000000000000000000000000000"

// TestGitleaksRangeFailsWhenNothingIsScanned covers the paths of the range script that
// stop before gitleaks runs, so no gitleaks binary is needed.
func TestGitleaksRangeFailsWhenNothingIsScanned(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	gitCommit(t, repo, "a.txt")
	second := gitCommit(t, repo, "b.txt")
	const missing = "1111111111111111111111111111111111111111"
	cases := map[string]struct {
		env        []string
		wantCode   int
		wantOutput string
	}{
		"an unknown event": {
			env:      []string{"EVENT_NAME=schedule", "HEAD_SHA=" + second},
			wantCode: 2, wantOutput: "No commit range for the schedule event",
		},
		"a pull request with no commits": {
			env: []string{"EVENT_NAME=pull_request", "PR_BASE_SHA=" + second,
				"PR_HEAD_SHA=" + second},
			wantCode: 2, wantOutput: "No commits in",
		},
		"a pull request whose base is not in the checkout": {
			env: []string{"EVENT_NAME=pull_request", "PR_BASE_SHA=" + missing,
				"PR_HEAD_SHA=" + second},
			wantCode: 2, wantOutput: "Could not list the commits",
		},
		"a push with no new commits passes": {
			env:      []string{"EVENT_NAME=push", "PUSH_BEFORE=" + second, "HEAD_SHA=" + second},
			wantCode: 0, wantOutput: "nothing to scan",
		},
		"a new ref without a default branch in the checkout": {
			env:      []string{"EVENT_NAME=push", "PUSH_BEFORE=" + zeroSHA, "HEAD_SHA=" + second},
			wantCode: 2, wantOutput: "Could not list the commits in origin/main",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := runScript(t, repo, "ci-gitleaks-range.sh", tc.env)
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

// TestInstallScriptsRejectBadInput covers the installers' argument and tool-version
// checks, which fail before anything is downloaded.
func TestInstallScriptsRejectBadInput(t *testing.T) {
	cases := map[string]struct {
		script     string
		toolsFile  string
		args       func(dir string) []string
		wantOutput string
	}{
		"gitleaks without a DIR": {
			script: "ci-install-gitleaks.sh", toolsFile: "gitleaks 8.30.1\n",
			args:       func(string) []string { return nil },
			wantOutput: "usage:",
		},
		"gitleaks without .tool-versions": {
			script:     "ci-install-gitleaks.sh",
			args:       func(dir string) []string { return []string{filepath.Join(dir, "bin")} },
			wantOutput: "gitleaks is not installed",
		},
		"gitleaks with a range, not an exact release": {
			script: "ci-install-gitleaks.sh", toolsFile: "gitleaks 8.x\n",
			args:       func(dir string) []string { return []string{filepath.Join(dir, "bin")} },
			wantOutput: "names no gitleaks release",
		},
		"terraform with a partial version": {
			script: "ci-install-terraform.sh",
			args: func(dir string) []string {
				return []string{"1.17", "linux_amd64", strings.Repeat("a", 64), dir}
			},
			wantOutput: "VERSION must be an exact release",
		},
		"terraform with a malformed checksum": {
			script: "ci-install-terraform.sh",
			args: func(dir string) []string {
				return []string{"1.17.2", "linux_amd64", "ABC", dir}
			},
			wantOutput: "SHA256 must be 64 lowercase hex digits",
		},
		"terraform with too few arguments": {
			script:     "ci-install-terraform.sh",
			args:       func(dir string) []string { return []string{"1.17.2", dir} },
			wantOutput: "usage:",
		},
		"goreleaser without .tool-versions": {
			script:     "install-goreleaser.sh",
			args:       func(dir string) []string { return []string{filepath.Join(dir, "bin")} },
			wantOutput: "GoReleaser is not installed",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.toolsFile != "" {
				writeFiles(t, dir, map[string]string{".tool-versions": tc.toolsFile})
			}
			got := runScript(t, dir, tc.script, nil, tc.args(dir)...)
			wantResult(t, got, 2, tc.wantOutput)
		})
	}
}

// installStubs are the commands ci-install-terraform.sh runs after its checks, as
// scripts that print how they were called. curl writes stubZip to the path after -o, and
// cygpath -u -S names the stub directory, so the Windows path runs the stub tar.exe.
var installStubs = map[string]string{
	"curl": `while (($#)); do
  if [[ $1 == -o ]]; then printf 'terraform zip\n' >"$2"; shift; fi
  shift
done`,
	"unzip":   `echo "unzip $*"`,
	"cygpath": `[[ $* == "-u -S" ]] && dirname "$0"`,
	"tar.exe": `echo "tar.exe $*"`,
}

// stubZip is what the stub curl downloads.
const stubZip = "terraform zip\n"

// TestInstallTerraformChecksAndUnpacks runs ci-install-terraform.sh with stub
// downloads: a zip that matches the checksum is unpacked with unzip, or with
// System32's tar.exe on Windows, where Git Bash has no unzip; one that does not match
// exits 1 and is not unpacked.
func TestInstallTerraformChecksAndUnpacks(t *testing.T) {
	stubs := t.TempDir()
	for name, body := range installStubs {
		script := "#!/usr/bin/env bash\nset -euo pipefail\n" + body + "\n"
		// The stubs run as commands, so they must be executable.
		//nolint:gosec // G306 a test stub in t.TempDir, run by the script under test
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sum := sha256.Sum256([]byte(stubZip))
	match := hex.EncodeToString(sum[:])
	cases := map[string]struct {
		runnerOS, sha256 string
		wantCode         int
		wantOutput       string
		notOutput        string
	}{
		"Linux unpacks with unzip": {
			runnerOS: "Linux", sha256: match,
			wantOutput: "unzip -q DIR/terraform_1.17.2_PLATFORM.zip -d DIR", notOutput: "tar.exe",
		},
		"Windows unpacks with System32's tar.exe": {
			runnerOS: "Windows", sha256: match,
			wantOutput: "tar.exe -xf DIR/terraform_1.17.2_PLATFORM.zip -C DIR",
			notOutput:  "unzip",
		},
		"a zip that does not match the checksum": {
			runnerOS: "Linux", sha256: strings.Repeat("a", 64), wantCode: 1,
			wantOutput: "has SHA-256 " + match, notOutput: "unzip",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			platform := strings.ToLower(tc.runnerOS) + "_amd64"
			env := []string{"RUNNER_OS=" + tc.runnerOS, "PATH=" + stubs + ":" + os.Getenv("PATH")}
			got := runScript(t, dir, "ci-install-terraform.sh", env,
				"1.17.2", platform, tc.sha256, dir)
			want := strings.NewReplacer("DIR", dir, "PLATFORM", platform).Replace(tc.wantOutput)
			wantResult(t, got, tc.wantCode, want)
			if strings.Contains(got.output, tc.notOutput) {
				t.Errorf("output contains %q:\n%s", tc.notOutput, got.output)
			}
		})
	}
}
