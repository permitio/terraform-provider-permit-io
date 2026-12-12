//go:build linux

package ciscripts

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	createScript = "ci-acc-environment-create.sh"
	deleteScript = "ci-acc-environment-delete.sh"
	sweepScript  = "ci-acc-environment-sweep.sh"
	// day is the age past which the sweep deletes a run's tf-acc- environment.
	day = 24 * time.Hour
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
		wantResult(t, got, 0, "Created environment tf-acc-42-3")
		if keys := fake.keys(); len(keys) != 1 || keys[0] != "tf-acc-42-3" {
			t.Fatalf("environments %v, want tf-acc-42-3 alone", keys)
		}
		stored, _ := fake.byKey("tf-acc-42-3")
		exports := githubEnv(t, env)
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
		wantResult(t, runScript(t, t.TempDir(), createScript, env), 0, "Created environment tf-acc-42-3")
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

	t.Run("refuses an environment the project already has", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add("tf-acc-42-3", 0)
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "failed with HTTP 409")
		if exports := githubEnv(t, env); exports != "" {
			t.Errorf("GITHUB_ENV holds %q, want nothing exported", exports)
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

	t.Run("refuses an environment ID with a line break and exports nothing", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.idValue = "7\nBASH_ENV=/tmp/x"
		env := with(accEnv(t, fake), "RUN_ID=42", "RUN_ATTEMPT=3")
		got := runScript(t, t.TempDir(), createScript, env)
		wantResult(t, got, 1, "has no single-line environment ID")
		if exports := githubEnv(t, env); exports != "" {
			t.Errorf("GITHUB_ENV holds %q, want nothing exported", exports)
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
		stored, found := fake.byKey("tf-acc-42-3")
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
	})
}

func TestDeleteAcceptanceEnvironment(t *testing.T) {
	t.Run("deletes the environment in the project the create step recorded", func(t *testing.T) {
		fake := newFakePermit(t)
		id := fake.add("tf-acc-42-3", 0)
		env := with(accEnv(t, fake), "TF_ACC_PROJECT_ID="+fakeProject, "TF_ACC_ENVIRONMENT_ID="+id)
		wantResult(t, runScript(t, t.TempDir(), deleteScript, env), 0, "Deleted environment")
		if keys := fake.keys(); len(keys) != 0 {
			t.Errorf("environments %v remain, want none", keys)
		}
	})

	t.Run("counts an environment that is already gone as deleted", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "TF_ACC_PROJECT_ID="+fakeProject, "TF_ACC_ENVIRONMENT_ID=99")
		got := runScript(t, t.TempDir(), deleteScript, env)
		wantResult(t, got, 0, "was already gone")
		if strings.Contains(got.output, "::warning") {
			t.Errorf("a 404 warns:\n%s", got.output)
		}
	})

	t.Run("warns and keeps the environment when the delete fails", func(t *testing.T) {
		fake := newFakePermit(t)
		id := fake.add("tf-acc-42-3", 0)
		fake.deleteStatus[id] = http.StatusInternalServerError
		env := with(accEnv(t, fake), "TF_ACC_PROJECT_ID="+fakeProject, "TF_ACC_ENVIRONMENT_ID="+id)
		got := runScript(t, t.TempDir(), deleteScript, env)
		wantResult(t, got, 0, "::warning title=Acceptance environment::")
		if keys := fake.keys(); len(keys) != 1 {
			t.Errorf("environments %v remain, want the one the delete refused", keys)
		}
	})

	t.Run("refuses a run without an environment ID", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "TF_ACC_PROJECT_ID="+fakeProject, "TF_ACC_ENVIRONMENT_ID=")
		wantResult(t, runScript(t, t.TempDir(), deleteScript, env), 2,
			"TF_ACC_ENVIRONMENT_ID is not set")
	})

	t.Run("refuses a run without a project ID", func(t *testing.T) {
		fake := newFakePermit(t)
		id := fake.add("tf-acc-42-3", 0)
		env := with(accEnv(t, fake), "TF_ACC_PROJECT_ID=", "TF_ACC_ENVIRONMENT_ID="+id)
		wantResult(t, runScript(t, t.TempDir(), deleteScript, env), 2,
			"TF_ACC_PROJECT_ID is not set")
		if keys := fake.keys(); len(keys) != 1 {
			t.Errorf("environments %v remain, want the one kept", keys)
		}
	})
}

func TestSweepAcceptanceEnvironments(t *testing.T) {
	t.Run("deletes the old run environments and keeps the rest", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add("tf-acc-101-1", 2*day)
		fake.add("keep-other", 2*day)
		fake.add("tf-acc-103-1", 2*day)
		fake.add("tf-acc-104-1", time.Hour)
		fake.add("tf-acc-105-2", 3*day)
		env := accEnv(t, fake)
		got := runScript(t, t.TempDir(), sweepScript, env)
		wantResult(t, got, 0, "Swept 3 tf-acc- environment(s)")
		want := []string{"keep-other", "tf-acc-104-1"}
		if keys := fake.keys(); strings.Join(keys, ",") != strings.Join(want, ",") {
			t.Errorf("environments %v remain, want %v", keys, want)
		}
	})

	t.Run("keeps old tf-acc- environments that no run named", func(t *testing.T) {
		fake := newFakePermit(t)
		// Only tf-acc-<run ID>-<run attempt>, both numbers, is a run's environment.
		kept := []string{"tf-acc-manual", "tf-acc-12", "tf-acc-12-3-x", "tf-acc-12-x",
			"tf-acc--3", "tfacc-12-3", "x-tf-acc-12-3", "TF-ACC-12-3"}
		for _, key := range kept {
			fake.add(key, 2*day)
		}
		fake.add("tf-acc-12-3", 2*day)
		env := accEnv(t, fake)
		got := runScript(t, t.TempDir(), sweepScript, env)
		wantResult(t, got, 0, "Swept 1 tf-acc- environment(s) older than a day, 0 not deleted")
		if keys := fake.keys(); strings.Join(keys, ",") != strings.Join(kept, ",") {
			t.Errorf("environments %v remain, want %v", keys, kept)
		}
	})

	t.Run("a dry run lists the old run environments and deletes none", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add("tf-acc-101-1", 2*day)
		fake.add("keep-other", 2*day)
		fake.add("tf-acc-103-1", 2*day)
		env := with(accEnv(t, fake), "DRY_RUN=1")
		got := runScript(t, t.TempDir(), sweepScript, env)
		wantResult(t, got, 0, "Would delete environment tf-acc-101-1.")
		if strings.Contains(got.output, "keep-other") {
			t.Errorf("the dry run lists an environment without the prefix:\n%s", got.output)
		}
		wantResult(t, got, 0, "Dry run: 2 tf-acc- environment(s) older than a day")
		if keys := fake.keys(); len(keys) != 3 {
			t.Errorf("environments %v, want all three kept", keys)
		}
	})

	t.Run("reports a failed delete and deletes the rest", func(t *testing.T) {
		fake := newFakePermit(t)
		failing := fake.add("tf-acc-101-1", 2*day)
		fake.add("tf-acc-102-1", 2*day)
		fake.deleteStatus[failing] = http.StatusInternalServerError
		env := accEnv(t, fake)
		got := runScript(t, t.TempDir(), sweepScript, env)
		wantResult(t, got, 1, "Deleting environment tf-acc-101-1 failed")
		if keys := fake.keys(); strings.Join(keys, ",") != "tf-acc-101-1" {
			t.Errorf("environments %v remain, want tf-acc-101-1 alone", keys)
		}
	})

	t.Run("counts a 404 on delete as deleted", func(t *testing.T) {
		fake := newFakePermit(t)
		gone := fake.add("tf-acc-101-1", 2*day)
		fake.deleteStatus[gone] = http.StatusNotFound
		env := accEnv(t, fake)
		got := runScript(t, t.TempDir(), sweepScript, env)
		wantResult(t, got, 0, "Swept 1 tf-acc- environment(s) older than a day, 0 not deleted")
	})

	t.Run("reads created_at with an offset, fractional seconds or no zone", func(t *testing.T) {
		fake := newFakePermit(t)
		now := time.Now()
		old := now.Add(-2 * day)
		// The offset ages sit either side of the one-day cutoff, so a sign error in the
		// offset moves them across it.
		fake.addRaw("tf-acc-201-1", now.Add(-25*time.Hour).In(time.FixedZone("", 2*60*60)).Format(
			"2006-01-02T15:04:05-07:00"))
		fake.addRaw("tf-acc-202-1", now.Add(-23*time.Hour).In(time.FixedZone("", -5*60*60)).Format(
			"2006-01-02T15:04:05-07:00"))
		fake.addRaw("tf-acc-203-1", now.In(time.FixedZone("", -5*60*60)).Format(
			"2006-01-02T15:04:05-07:00"))
		fake.addRaw("tf-acc-204-1", old.UTC().Format("2006-01-02T15:04:05"))
		fake.addRaw("tf-acc-205-1", old.UTC().Format("2006-01-02T15:04:05.000000Z"))
		env := accEnv(t, fake)
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 0,
			"Swept 3 tf-acc- environment(s) older than a day, 0 not deleted")
		want := "tf-acc-202-1,tf-acc-203-1"
		if keys := fake.keys(); strings.Join(keys, ",") != want {
			t.Errorf("environments %v remain, want %s", keys, want)
		}
	})

	t.Run("refuses a tf-acc- created_at it cannot read and deletes nothing", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add("tf-acc-101-1", 2*day)
		fake.addRaw("tf-acc-301-1", "yesterday")
		env := accEnv(t, fake)
		got := runScript(t, t.TempDir(), sweepScript, env)
		wantResult(t, got, 1, "tf-acc-301-1: created_at \"yesterday\" is not an ISO 8601")
		if keys := fake.keys(); len(keys) != 2 {
			t.Errorf("environments %v remain, want both kept", keys)
		}
	})

	t.Run("ignores an unreadable created_at of another key", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.addRaw("keep-other", nil)
		fake.addRaw("tf-acc-manual", "yesterday")
		fake.add("tf-acc-101-1", 2*day)
		env := accEnv(t, fake)
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 0, "Swept 1 tf-acc-")
		if keys := fake.keys(); strings.Join(keys, ",") != "keep-other,tf-acc-manual" {
			t.Errorf("environments %v remain, want keep-other and tf-acc-manual", keys)
		}
	})

	t.Run("refuses a listing that is not an array", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.listBody = `{"data": []}`
		env := accEnv(t, fake)
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 1, "is not an array")
	})

	t.Run("refuses a key the API does not accept", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "PERMITIO_PROJECT_API_KEY=permit_key_wrong")
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 1, "failed with HTTP 401")
	})

	t.Run("refuses a key with no project in its scope", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add("tf-acc-101-1", 2*day)
		fake.scopeBody = `{"organization_id": "organization-1", "project_id": null}`
		env := accEnv(t, fake)
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 2, "is not a project-level key")
		if keys := fake.keys(); len(keys) != 1 {
			t.Errorf("environments %v remain, want the one kept", keys)
		}
	})

	t.Run("refuses an environment-level key", func(t *testing.T) {
		fake := newFakePermit(t)
		fake.add("tf-acc-101-1", 2*day)
		fake.scopeBody = `{"organization_id": "organization-1", "project_id": "project-1",` +
			` "environment_id": "environment-1"}`
		env := accEnv(t, fake)
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 2, "is an environment-level key")
		if keys := fake.keys(); len(keys) != 1 {
			t.Errorf("environments %v remain, want the one kept", keys)
		}
	})

	t.Run("refuses a DRY_RUN that is not 1", func(t *testing.T) {
		fake := newFakePermit(t)
		env := with(accEnv(t, fake), "DRY_RUN=yes")
		wantResult(t, runScript(t, t.TempDir(), sweepScript, env), 2, "DRY_RUN must be 1")
	})
}
