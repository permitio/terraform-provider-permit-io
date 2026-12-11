//go:build linux

package ciscripts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// result is one script run: its exit code and the output it wrote to stdout and stderr.
type result struct {
	code   int
	output string
}

// repoRoot is the repository root, two directories above this package's directory
// that go test runs the tests in.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root %s: %v", root, err)
	}
	return root
}

// runScript runs .github/scripts/name with bash in dir, with env added to the test's
// environment, and returns its exit code and output.
func runScript(t *testing.T, dir, name string, env []string, args ...string) result {
	t.Helper()
	script := filepath.Join(repoRoot(t), ".github", "scripts", name)
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	code := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running %s: %v", name, err)
		}
		code = exitErr.ExitCode()
	}
	return result{code: code, output: out.String()}
}

// wantResult fails the test unless the run exited with wantCode and printed text that
// contains wantOutput.
func wantResult(t *testing.T, got result, wantCode int, wantOutput string) {
	t.Helper()
	if got.code != wantCode {
		t.Errorf("exit code %d, want %d; output:\n%s", got.code, wantCode, got.output)
	}
	if !strings.Contains(got.output, wantOutput) {
		t.Errorf("output does not contain %q:\n%s", wantOutput, got.output)
	}
}

// writeFiles writes each fixture file under dir, creating its directories.
func writeFiles(t *testing.T, dir string, files map[string]string) {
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
