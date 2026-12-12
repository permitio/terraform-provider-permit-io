//go:build linux

package ciscripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const schemaChangesScript = "ci-check-schema-changes.sh"

const schemaPath = "internal/provider/testdata/provider-schema.json"

// git runs git in dir with a fixed commit identity, so the fixtures need no global config.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// schemaRemote returns a repository whose branch has one commit, which holds the schema
// snapshot when withSchema is set and nothing else.
func schemaRemote(t *testing.T, branch string, withSchema bool) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "--quiet", "-b", branch)
	files := map[string]string{"README.md": "fixture\n"}
	if withSchema {
		files[schemaPath] = `{"format_version":"1.0"}`
	}
	writeFiles(t, dir, files)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "--quiet", "-m", "fixture")
	return dir
}

// stubSchemadiff returns a schemadiff that prints a fixed report and exits with the
// STUB_EXIT variable, so the tests choose the comparison's result.
func stubSchemadiff(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "schemadiff")
	script := "#!/usr/bin/env bash\necho schema diff output\nexit \"${STUB_EXIT:-0}\"\n"
	//nolint:gosec // G306 a stub the script runs
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckSchemaChanges(t *testing.T) {
	cases := map[string]struct {
		base       string
		withSchema bool
		stubExit   string
		labels     string
		wantCode   int
		wantOutput string
	}{
		"no breaking change": {
			base: "main", withSchema: true, stubExit: "0", labels: "[]",
			wantCode: 0, wantOutput: "schema diff output",
		},
		"breaking change without the label": {
			base: "main", withSchema: true, stubExit: "1", labels: `["bug"]`,
			wantCode: 1, wantOutput: "add the breaking-change label",
		},
		"breaking change with the label": {
			base: "main", withSchema: true, stubExit: "1", labels: `["breaking-change"]`,
			wantCode: 0, wantOutput: "Allowed by the breaking-change label",
		},
		"labels that are not JSON": {
			base: "main", withSchema: true, stubExit: "1", labels: "breaking-change",
			wantCode: 2, wantOutput: "Could not read the labels",
		},
		"schema comparison that could not run": {
			base: "main", withSchema: true, stubExit: "2", labels: `["breaking-change"]`,
			wantCode: 2, wantOutput: "schema diff output",
		},
		"main without a schema snapshot": {
			base: "main", withSchema: false, stubExit: "0", labels: "[]",
			wantCode: 2, wantOutput: "main has no internal/provider/testdata/provider-schema.json",
		},
		"another base without a schema snapshot": {
			base: "release-1.0", withSchema: false, stubExit: "0", labels: "[]",
			wantCode: 0, wantOutput: "no base schema: release-1.0 has no",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			remote := schemaRemote(t, tc.base, tc.withSchema)
			work := t.TempDir()
			git(t, work, "init", "--quiet")
			summary := filepath.Join(t.TempDir(), "summary.md")
			got := runScript(t, work, schemaChangesScript, []string{
				"BASE_REF=" + tc.base,
				"REPO_URL=file://" + remote,
				"SCHEMA=" + schemaPath,
				"SCHEMADIFF=" + stubSchemadiff(t),
				"LABELS=" + tc.labels,
				"GITHUB_STEP_SUMMARY=" + summary,
				"STUB_EXIT=" + tc.stubExit,
			})
			wantResult(t, got, tc.wantCode, tc.wantOutput)
		})
	}
}

func TestCheckSchemaChangesNeedsItsVariables(t *testing.T) {
	got := runScript(t, t.TempDir(), schemaChangesScript, []string{"BASE_REF=main"})
	wantResult(t, got, 2, "REPO_URL is not set")
}
