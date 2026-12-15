//go:build linux

package ciscripts

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	createScript = "ci-acc-environment-create.sh"
	// runKey is the environment key a run with RUN_ID 42 and RUN_ATTEMPT 3 creates.
	runKey = "tf-acc-42-3-test"
	// recorded is what the create step writes to GITHUB_ENV before it sends the create
	// request, so the delete step can find the environment by key.
	recorded = "TF_ACC_PROJECT_ID=" + fakeProject + "\nTF_ACC_ENVIRONMENT_KEY=" + runKey + "\n"
)

// accEnv is the environment of a script run: the fake's URL, the project-level key, and
// the GITHUB_ENV file the run writes its exports to.
func accEnv(t *testing.T, fake *fakePermit) []string {
	t.Helper()
	return []string{
		"PERMITIO_API_URL=" + fake.server.URL,
		"PERMITIO_PROJECT_API_KEY=" + fakeProjectKey,
		"GITHUB_ENV=" + filepath.Join(t.TempDir(), "github_env"),
	}
}

// githubEnv returns the exports a script wrote to the GITHUB_ENV file of env.
func githubEnv(t *testing.T, env []string) string {
	t.Helper()
	for _, entry := range env {
		if path, found := strings.CutPrefix(entry, "GITHUB_ENV="); found {
			data, err := os.ReadFile(path)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			return string(data)
		}
	}
	t.Fatal("no GITHUB_ENV in the environment")
	return ""
}

// with returns env with the entries of extra added, each replacing one of env with the
// same name, so a test can blank or change one input.
func with(env []string, extra ...string) []string {
	out := append([]string{}, env...)
	for _, entry := range extra {
		name, _, _ := strings.Cut(entry, "=")
		replaced := false
		for i, existing := range out {
			if strings.HasPrefix(existing, name+"=") {
				out[i] = entry
				replaced = true
			}
		}
		if !replaced {
			out = append(out, entry)
		}
	}
	return out
}

func TestCreateAcceptanceEnvironment(t *testing.T) {
	t.Run("creates the run's environment and exports its key", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 0, "Created environment "+runKey)
		if keys := fake.keys(); len(keys) != 1 || keys[0] != runKey {
			t.Fatalf("environments %v, want %s alone", keys, runKey)
		}
		stored, _ := fake.byKey(runKey)
		exports := githubEnv(t, env)
		if !strings.HasPrefix(exports, recorded) {
			t.Errorf("GITHUB_ENV does not start with the project and the key:\n%s", exports)
		}
		if !strings.Contains(exports, "PERMITIO_API_KEY="+stored.secret+"\n") {
			t.Errorf("GITHUB_ENV does not export the environment's key:\n%s", exports)
		}
		if !strings.Contains(exports, "TF_ACC_ENVIRONMENT_ID="+stored.id+"\n") {
			t.Errorf("GITHUB_ENV does not export the environment's ID:\n%s", exports)
		}
		if !strings.Contains(exports, "TF_ACC_PROJECT_ID="+fakeProject+"\n") {
			t.Errorf("GITHUB_ENV does not export the project's ID:\n%s", exports)
		}
		if !strings.Contains(got.output, "::add-mask::"+stored.secret) {
			t.Errorf("the key is not masked in the log:\n%s", got.output)
		}
	})

	t.Run("accepts a 201 from the create call", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.createStatus = http.StatusCreated
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		wantResult(t, runScript(t, t.TempDir(), createScript, env), 0, "Created environment "+runKey)
		if keys := fake.keys(); len(keys) != 1 {
			t.Errorf("environments %v, want the one created", keys)
		}
	})

	t.Run("refuses a key the API does not accept", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3",
			"PERMITIO_PROJECT_API_KEY=permit_key_wrong")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "failed with HTTP 401")
		if keys := fake.keys(); len(keys) != 0 {
			t.Errorf("environments %v, want none", keys)
		}
		if exports := githubEnv(t, env); exports != "" {
			t.Errorf("GITHUB_ENV holds %q, want nothing exported", exports)
		}
	})

	t.Run("refuses a scope the API fails to answer", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.scopeStatus = http.StatusInternalServerError
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "failed with HTTP 500")
		if keys := fake.keys(); len(keys) != 0 {
			t.Errorf("environments %v, want none", keys)
		}
	})

	t.Run("refuses a key with no project in its scope", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.scopeBody = `{"organization_id": "organization-1", "project_id": null}`
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 2, "is not a project-level key")
		if keys := fake.keys(); len(keys) != 0 {
			t.Errorf("environments %v, want none", keys)
		}
		if exports := githubEnv(t, env); exports != "" {
			t.Errorf("GITHUB_ENV holds %q, want nothing exported", exports)
		}
	})

	t.Run("refuses an environment-level key", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.scopeBody = `{"organization_id": "organization-1", "project_id": "project-1",` +
			` "environment_id": "environment-1"}`
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 2, "is an environment-level key")
		if keys := fake.keys(); len(keys) != 0 {
			t.Errorf("environments %v, want none", keys)
		}
	})

	t.Run("records the key before a create the API refuses", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add(runKey, 0)
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "failed with HTTP 409")
		if exports := githubEnv(t, env); exports != recorded {
			t.Errorf("GITHUB_ENV holds %q, want the project and the key alone", exports)
		}
	})

	t.Run("takes no ID from an answer that names another environment", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.answerKey = "tf-acc-1-1-test"
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "does not name it with an ID")
		if exports := githubEnv(t, env); exports != recorded {
			t.Errorf("GITHUB_ENV holds %q, want the project and the key alone", exports)
		}
	})

	t.Run("refuses an environment key answer with no secret", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.omitSecret = true
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "has no secret")
		exports := githubEnv(t, env)
		if strings.Contains(exports, "PERMITIO_API_KEY=") {
			t.Errorf("GITHUB_ENV exports a key without a secret:\n%s", exports)
		}
	})

	t.Run("refuses an environment ID with a line break and exports no ID", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.idValue = "7\nBASH_ENV=/tmp/x"
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "has no single-line environment ID")
		if exports := githubEnv(t, env); exports != recorded {
			t.Errorf("GITHUB_ENV holds %q, want the project and the key alone", exports)
		}
	})

	t.Run("refuses a key with a line break and exports no key", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.secretValue = "permit_key_one\nBASH_ENV=/tmp/x"
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "has no single-line key")
		if exports := githubEnv(t, env); strings.Contains(exports, "PERMITIO_API_KEY=") {
			t.Errorf("GITHUB_ENV exports a key with a line break:\n%s", exports)
		}
	})

	t.Run("exports the IDs when the key read fails after the create", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.keyStatus = http.StatusInternalServerError
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "failed with HTTP 500")
		stored, found := fake.byKey(runKey)
		if !found {
			t.Fatal("the environment was not created")
		}
		exports := githubEnv(t, env)
		if !strings.Contains(exports, "TF_ACC_ENVIRONMENT_ID="+stored.id+"\n") {
			t.Errorf("GITHUB_ENV does not export the environment's ID:\n%s", exports)
		}
		if !strings.Contains(exports, "TF_ACC_PROJECT_ID="+fakeProject+"\n") {
			t.Errorf("GITHUB_ENV does not export the project's ID:\n%s", exports)
		}
		if strings.Contains(exports, "PERMITIO_API_KEY=") {
			t.Errorf("GITHUB_ENV exports a key the read did not return:\n%s", exports)
		}
	})

	t.Run("refuses a run number that is not a number", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "RUN_ID=4x2", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 2, "RUN_ID must be a number")
		if keys := fake.keys(); len(keys) != 0 {
			t.Errorf("environments %v, want none", keys)
		}
	})

	t.Run("refuses a missing input", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3", "PERMITIO_PROJECT_API_KEY=")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 2, "PERMITIO_PROJECT_API_KEY is not set")
		wantResult(t, got, 2, "organization secret PERMITIO_SDK_CI_PROJECT_API_KEY")
	})
}
