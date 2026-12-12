package mockpermit

import (
	"net/http"
	"strings"
	"testing"
)

const apiKeysPath = "/v2/api-key" //nolint:gosec // G101: a URL path, not a key.

// TestAPIKeyState creates a key of each object type, reads each by its ID in
// either form, and deletes them: a key with a name is stored under it and one
// without under its ID, the object type and access level default as in the API,
// a name is not an ID, and a key that is gone is not found.
func TestAPIKeyState(t *testing.T) {
	m := New(t, APIKeys, Environments)
	send(t, m, http.MethodPost, "/v2/projects/"+OtherProjectKey+"/envs",
		`{"key": "dev", "name": "Dev"}`, http.StatusOK)

	organizationKey := send(t, m, http.MethodPost, apiKeysPath, `{"organization_id": "`+
		dashedID(OrganizationID)+`", "name": "ci", "object_type": "org",
		"access_level": "read"}`, http.StatusOK)
	wantObject(t, organizationKey, `{"id": "`+ObjectID(2)+`", "name": "ci",
		"organization_id": "`+OrganizationID+`", "project_id": null,
		"environment_id": null, "object_type": "org", "access_level": "read",
		"owner_type": "member", "secret": "permit_key_mock`+ObjectID(2)+`",
		"created_at": "`+timestamp+`", "last_used_at": null}`)
	wantIDFields(t, "the created API key", organizationKey)
	projectKey := send(t, m, http.MethodPost, apiKeysPath, `{"organization_id": "`+
		OrganizationID+`", "object_type": "project", "access_level": "write",
		"project_id": "`+strings.ToUpper(OtherProjectID)+`"}`, http.StatusOK)
	wantFields(t, projectKey, `{"id": "`+ObjectID(3)+`", "name": null,
		"project_id": "`+OtherProjectID+`", "environment_id": null}`)
	environmentKey := send(t, m, http.MethodPost, apiKeysPath, `{"organization_id": "`+
		OrganizationID+`", "name": "pdp", "project_id": "`+OtherProjectID+`",
		"environment_id": "`+dashedID(ObjectID(1))+`"}`, http.StatusOK)
	wantFields(t, environmentKey, `{"object_type": "env", "access_level": "admin",
		"project_id": "`+OtherProjectID+`", "environment_id": "`+ObjectID(1)+`"}`)
	wantStoredKeys(t, m, "api_keys/"+ObjectID(3), "api_keys/ci", "api_keys/pdp",
		"environments/"+OtherProjectKey+":dev")

	for _, path := range []string{
		apiKeysPath + "/" + ObjectID(2), apiKeysPath + "/" + dashedID(ObjectID(2)),
		apiKeysPath + "/" + strings.ToUpper(ObjectID(2)),
	} {
		wantObject(t, send(t, m, http.MethodGet, path, "", http.StatusOK),
			compactJSON(organizationKey))
	}
	send(t, m, http.MethodGet, apiKeysPath+"/ci", "", http.StatusNotFound)

	for _, id := range []string{ObjectID(2), ObjectID(3), ObjectID(4)} {
		send(t, m, http.MethodDelete, apiKeysPath+"/"+id, "", http.StatusNoContent)
		send(t, m, http.MethodGet, apiKeysPath+"/"+id, "", http.StatusNotFound)
		send(t, m, http.MethodDelete, apiKeysPath+"/"+id, "", http.StatusNotFound)
	}
	wantStoredKeys(t, m, "environments/"+OtherProjectKey+":dev")
}

// TestAPIKeyBodyErrors sends bodies the API rejects, and bodies the fake does not
// model, and checks that none is stored.
func TestAPIKeyBodyErrors(t *testing.T) {
	const organization = `"organization_id": "` + OrganizationID + `"`
	tests := []struct {
		name, body string
		wantStatus int
		// wantTestError is in the test error the request causes, or "" for none.
		wantTestError string
	}{
		{
			name: "organization missing", body: `{"object_type": "org"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown object type", body: `{` + organization + `, "object_type": "team"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name:       "unknown access level",
			body:       `{` + organization + `, "object_type": "org", "access_level": "owner"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "name not a string", body: `{` + organization + `, "object_type": "org",
				"name": 1}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "project by key", body: `{` + organization + `, "object_type": "project",
				"project_id": "` + ProjectKey + `"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "environment by key", body: `{` + organization + `, "project_id": "` +
				ProjectID + `", "environment_id": "` + EnvironmentKey + `"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown field", body: `{` + organization + `, "object_type": "org",
				"color": "red"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown project", body: `{` + organization + `, "object_type": "project",
				"project_id": "` + ObjectID(99) + `"}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "environment of another project", body: `{` + organization + `,
				"project_id": "` + OtherProjectID + `", "environment_id": "` +
				EnvironmentID + `"}`,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "another organization", body: `{"organization_id": "` + ProjectID + `",
				"object_type": "org"}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "the body names an organization other than the fake's",
		},
		{
			name: "owner type", body: `{` + organization + `, "object_type": "org",
				"owner_type": "member"}`,
			wantStatus: http.StatusNotImplemented, wantTestError: "the body sets owner_type",
		},
		{
			name: "organization key with a project", body: `{` + organization + `,
				"object_type": "org", "project_id": "` + ProjectID + `"}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "that the object type org does not have",
		},
		{
			name:          "project key without a project",
			body:          `{` + organization + `, "object_type": "project"}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "that the object type project does not have",
		},
		{
			name: "environment key without an environment", body: `{` + organization + `,
				"object_type": "env", "project_id": "` + ProjectID + `"}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "that the object type env does not have",
		},
		{
			name: "second key with a name", body: `{` + organization + `,
				"object_type": "org", "name": "ci"}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "the body names a second API key ci",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, APIKeys)
			send(t, m, http.MethodPost, apiKeysPath, `{`+organization+`, "name": "ci",
				"object_type": "org", "access_level": "read"}`, http.StatusOK)

			send(t, m, http.MethodPost, apiKeysPath, tt.body, tt.wantStatus)

			got := rec.take()
			switch {
			case tt.wantTestError == "" && len(got) != 0:
				t.Errorf("test errors = %q, want none", got)
			case tt.wantTestError != "" &&
				(len(got) != 1 || !strings.Contains(got[0], tt.wantTestError)):
				t.Errorf("test errors = %q, want one containing %q", got, tt.wantTestError)
			}
			wantStoredKeys(t, m, "api_keys/ci")
		})
	}
}

// TestEnvironmentAPIKey reads the own key of an environment the fake knows by
// key and by ID, of a built-in one and of one Environments created, and checks
// that the key of an environment that is gone, or of an unknown project or
// environment, is not found, and that the read stores nothing.
func TestEnvironmentAPIKey(t *testing.T) {
	m := New(t, APIKeys, Environments)
	send(t, m, http.MethodPost, "/v2/projects/"+OtherProjectKey+"/envs",
		`{"key": "dev", "name": "Dev"}`, http.StatusOK)

	builtIn := `{"id": "` + EnvironmentAPIKeyID(EnvironmentID) + `",
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `", "object_type": "env",
		"access_level": "admin", "owner_type": "pdp_config", "name": null,
		"secret": "` + EnvironmentAPIKeySecret(EnvironmentID) + `",
		"created_at": "` + timestamp + `", "last_used_at": null}`
	for _, path := range []string{
		apiKeysPath + "/" + ProjectKey + "/" + EnvironmentKey,
		apiKeysPath + "/" + dashedID(ProjectID) + "/" + strings.ToUpper(EnvironmentID),
	} {
		got := send(t, m, http.MethodGet, path, "", http.StatusOK)
		wantObject(t, got, builtIn)
		wantIDFields(t, "the environment's API key", got)
	}
	wantFields(t, send(t, m, http.MethodGet, apiKeysPath+"/"+OtherProjectKey+"/dev", "",
		http.StatusOK), `{"id": "`+EnvironmentAPIKeyID(ObjectID(1))+`",
		"project_id": "`+OtherProjectID+`", "environment_id": "`+ObjectID(1)+`",
		"secret": "`+EnvironmentAPIKeySecret(ObjectID(1))+`"}`)
	if EnvironmentAPIKeyID(ObjectID(1)) == EnvironmentAPIKeyID(EnvironmentID) {
		t.Errorf("two environments have the API key ID %s", EnvironmentAPIKeyID(EnvironmentID))
	}

	for _, path := range []string{
		apiKeysPath + "/missing/" + EnvironmentKey,
		apiKeysPath + "/" + ProjectKey + "/missing",
		apiKeysPath + "/" + OtherProjectKey + "/" + EnvironmentKey,
	} {
		send(t, m, http.MethodGet, path, "", http.StatusNotFound)
	}
	send(t, m, http.MethodDelete, "/v2/projects/"+OtherProjectKey+"/envs/dev", "",
		http.StatusNoContent)
	send(t, m, http.MethodGet, apiKeysPath+"/"+OtherProjectKey+"/dev", "", http.StatusNotFound)
	wantStoredKeys(t, m)
}
