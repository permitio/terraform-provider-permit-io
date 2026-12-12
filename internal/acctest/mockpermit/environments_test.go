package mockpermit

import (
	"net/http"
	"strings"
	"testing"
)

const (
	environmentsPath      = "/v2/projects/" + ProjectID + "/envs"
	otherEnvironmentsPath = "/v2/projects/" + OtherProjectKey + "/envs"
)

// TestEnvironmentState creates environments in the fake's project, by its ID, and
// in the other project, by its key, reads them by key and by ID in either form of
// their project, reads a project, updates one and deletes them: the key of an
// environment of the project, a built-in one included, is refused, another project
// may have an environment with the same key, an unknown project is not found, and
// an environment that is gone is not found.
func TestEnvironmentState(t *testing.T) {
	m := New(t, Environments)

	created := send(t, m, http.MethodPost, environmentsPath, `{"key": "staging",
		"name": "Staging", "description": "Before production"}`, http.StatusOK)
	send(t, m, http.MethodPost, otherEnvironmentsPath, `{"key": "staging",
		"name": "Other staging", "custom_branch_name": "release"}`, http.StatusOK)

	staging := `{"id": "` + ObjectID(1) + `", "key": "staging", "name": "Staging",
		"description": "Before production", "custom_branch_name": null,
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"jwks": null, "settings": {}, "created_at": "` + timestamp + `",
		"updated_at": "` + timestamp + `"}`
	wantObject(t, created, staging)
	wantIDFields(t, "the created environment", created)
	for _, path := range []string{
		environmentsPath + "/staging",
		"/v2/projects/" + ProjectKey + "/envs/staging",
		"/v2/projects/" + dashedID(ProjectID) + "/envs/" + strings.ToUpper(ObjectID(1)),
	} {
		wantObject(t, send(t, m, http.MethodGet, path, "", http.StatusOK), staging)
	}
	wantFields(t, send(t, m, http.MethodGet, otherEnvironmentsPath+"/"+ObjectID(2), "",
		http.StatusOK), `{"key": "staging", "name": "Other staging",
		"custom_branch_name": "release", "project_id": "`+OtherProjectID+`"}`)
	send(t, m, http.MethodGet, otherEnvironmentsPath+"/"+ObjectID(1), "", http.StatusNotFound)
	wantFields(t, send(t, m, http.MethodGet, "/v2/projects/"+OtherProjectKey, "",
		http.StatusOK), `{"id": "`+OtherProjectID+`"}`)
	send(t, m, http.MethodGet, "/v2/projects/missing", "", http.StatusNotFound)
	for _, key := range []string{"staging", EnvironmentKey, OtherEnvironmentKey} {
		wantFields(t, send(t, m, http.MethodPost, environmentsPath, `{"key": "`+key+`",
			"name": "Again"}`, http.StatusConflict), `{"error_code": "DUPLICATE_ENTITY"}`)
	}
	wantStoredKeys(t, m, "environments/"+OtherProjectKey+":staging",
		"environments/"+ProjectKey+":staging")

	wantObject(t, send(t, m, http.MethodPatch, environmentsPath+"/staging", `{
		"name": "Stage", "description": null, "custom_branch_name": "stage"}`,
		http.StatusOK), strings.NewReplacer(`"Staging"`, `"Stage"`,
		`"Before production"`, `null`, `"custom_branch_name": null`,
		`"custom_branch_name": "stage"`).Replace(staging))
	wantFields(t, send(t, m, http.MethodPatch, environmentsPath+"/staging", `{
		"description": "Kept name"}`, http.StatusOK), `{"name": "Stage",
		"description": "Kept name", "custom_branch_name": "stage"}`)

	send(t, m, http.MethodDelete, environmentsPath+"/"+ObjectID(1), "", http.StatusNoContent)
	send(t, m, http.MethodGet, environmentsPath+"/staging", "", http.StatusNotFound)
	send(t, m, http.MethodPatch, environmentsPath+"/staging", `{"name": "Gone"}`,
		http.StatusNotFound)
	send(t, m, http.MethodDelete, environmentsPath+"/staging", "", http.StatusNotFound)
	wantStoredKeys(t, m, "environments/"+OtherProjectKey+":staging")
}

// TestEnvironmentKeyOfADeletedEnvironment deletes an environment and creates
// another with its key in the same project, and checks that an update, a delete
// and the read of the environment's own API key that name it by that key answer
// 404, as the API's cache of environments by key does, while a read by key and
// every request by its ID reach the new environment, and the key of a deleted
// environment of another project is not affected.
func TestEnvironmentKeyOfADeletedEnvironment(t *testing.T) {
	m := New(t, Environments, APIKeys)

	send(t, m, http.MethodPost, environmentsPath, `{"key": "staging", "name": "Staging"}`,
		http.StatusOK)
	send(t, m, http.MethodPost, otherEnvironmentsPath, `{"key": "dev", "name": "Dev"}`,
		http.StatusOK)
	send(t, m, http.MethodDelete, environmentsPath+"/staging", "", http.StatusNoContent)
	send(t, m, http.MethodPost, environmentsPath, `{"key": "staging", "name": "Again"}`,
		http.StatusOK)
	recreated := environmentsPath + "/" + ObjectID(3)

	wantFields(t, send(t, m, http.MethodGet, environmentsPath+"/staging", "",
		http.StatusOK), `{"id": "`+ObjectID(3)+`", "name": "Again"}`)
	wantFields(t, send(t, m, http.MethodPatch, environmentsPath+"/staging",
		`{"name": "Stale"}`, http.StatusNotFound), `{"error_code": "NOT_FOUND"}`)
	send(t, m, http.MethodGet, "/v2/api-key/"+ProjectID+"/staging", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, environmentsPath+"/staging", "", http.StatusNotFound)
	wantStoredKeys(t, m, "environments/"+OtherProjectKey+":dev",
		"environments/"+ProjectKey+":staging")

	wantFields(t, send(t, m, http.MethodPatch, recreated, `{"name": "Fresh"}`,
		http.StatusOK), `{"name": "Fresh"}`)
	wantFields(t, send(t, m, http.MethodGet, "/v2/api-key/"+ProjectID+"/"+ObjectID(3), "",
		http.StatusOK), `{"environment_id": "`+ObjectID(3)+`"}`)
	send(t, m, http.MethodDelete, recreated, "", http.StatusNoContent)
	send(t, m, http.MethodDelete, otherEnvironmentsPath+"/dev", "", http.StatusNoContent)
	send(t, m, http.MethodPost, otherEnvironmentsPath, `{"key": "staging", "name": "S"}`,
		http.StatusOK)
	send(t, m, http.MethodPatch, otherEnvironmentsPath+"/staging", `{"name": "T"}`,
		http.StatusOK)
	wantStoredKeys(t, m, "environments/"+OtherProjectKey+":staging")
}

// TestEnvironmentBuiltIns reads the environments the fake keeps without storing
// them, through Environments as through ScopeLookups, and checks that an update or
// a delete of one fails the test, and that the other project has none of them.
func TestEnvironmentBuiltIns(t *testing.T) {
	rec := &errorRecorder{TB: t}
	m := New(rec, Environments)

	wantFields(t, send(t, m, http.MethodGet, environmentsPath+"/"+EnvironmentKey, "",
		http.StatusOK), `{"id": "`+EnvironmentID+`", "project_id": "`+ProjectID+`"}`)
	wantFields(t, send(t, m, http.MethodGet, environmentsPath+"/"+OtherEnvironmentID, "",
		http.StatusOK), `{"key": "`+OtherEnvironmentKey+`"}`)
	send(t, m, http.MethodGet, otherEnvironmentsPath+"/"+EnvironmentKey, "",
		http.StatusNotFound)
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("reads of the built-in environments failed the test: %q", got)
	}

	for _, request := range []struct{ method, body, what string }{
		{http.MethodPatch, `{"name": "Renamed"}`, "updates"},
		{http.MethodDelete, "", "deletes"},
	} {
		send(t, m, request.method, environmentsPath+"/"+EnvironmentKey, request.body,
			http.StatusNotImplemented)
		got := rec.take()
		want := "the request " + request.what + " an environment the fake only reads"
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("%s of a built-in environment: test errors = %q, want one containing %q",
				request.method, got, want)
		}
	}
	wantStoredKeys(t, m)
}

// TestEnvironmentBodyErrors sends bodies the API rejects, and bodies with fields
// the fake does not model, and checks that none changes what the fake stores.
func TestEnvironmentBodyErrors(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		wantStatus               int
		// wantTestError is in the test error the request causes, or "" for none.
		wantTestError string
	}{
		{
			name: "key missing", method: http.MethodPost, path: environmentsPath,
			body: `{"name": "Staging"}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "key with a dot", method: http.MethodPost, path: environmentsPath,
			body: `{"key": "a.b", "name": "Staging"}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "name missing", method: http.MethodPost, path: environmentsPath,
			body: `{"key": "staging"}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "name null", method: http.MethodPatch, path: environmentsPath + "/dev",
			body: `{"name": null}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "description not a string", method: http.MethodPost, path: environmentsPath,
			body:       `{"key": "staging", "name": "Staging", "description": 1}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "custom branch name not a string", method: http.MethodPatch,
			path: environmentsPath + "/dev", body: `{"custom_branch_name": true}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown field", method: http.MethodPost, path: environmentsPath,
			body:       `{"key": "staging", "name": "Staging", "color": "red"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "key in an update", method: http.MethodPatch, path: environmentsPath + "/dev",
			body: `{"key": "development"}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown project", method: http.MethodPost, path: "/v2/projects/missing/envs",
			body: `{"key": "staging", "name": "Staging"}`, wantStatus: http.StatusNotFound,
		},
		{
			name: "settings", method: http.MethodPost, path: environmentsPath,
			body:       `{"key": "staging", "name": "Staging", "settings": {}}`,
			wantStatus: http.StatusNotImplemented, wantTestError: "the body sets settings",
		},
		{
			name: "jwks", method: http.MethodPatch, path: environmentsPath + "/dev",
			body: `{"jwks": null}`, wantStatus: http.StatusNotImplemented,
			wantTestError: "the body sets jwks",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, Environments)
			send(t, m, http.MethodPost, environmentsPath, `{"key": "dev", "name": "Dev"}`,
				http.StatusOK)

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			got := rec.take()
			switch {
			case tt.wantTestError == "" && len(got) != 0:
				t.Errorf("test errors = %q, want none", got)
			case tt.wantTestError != "" &&
				(len(got) != 1 || !strings.Contains(got[0], tt.wantTestError)):
				t.Errorf("test errors = %q, want one containing %q", got, tt.wantTestError)
			}
			wantObject(t, send(t, m, http.MethodGet, environmentsPath+"/dev", "",
				http.StatusOK), `{"id": "`+ObjectID(1)+`", "key": "dev", "name": "Dev",
				"description": null, "custom_branch_name": null, "jwks": null,
				"settings": {}, "organization_id": "`+OrganizationID+`",
				"project_id": "`+ProjectID+`", "created_at": "`+timestamp+`",
				"updated_at": "`+timestamp+`"}`)
			wantStoredKeys(t, m, "environments/"+ProjectKey+":dev")
		})
	}
}
