package mockpermit

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// TestKeyLevelScope checks the scope the fake reports for a key of each level: the
// IDs it has, and null for the project and environment a key of its level does
// not have, as the API sends them.
func TestKeyLevelScope(t *testing.T) {
	tests := []struct {
		name  string
		level KeyLevel
		want  string
	}{
		{
			name: "environment-level key", level: EnvironmentLevel,
			want: `{"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID +
				`", "environment_id": "` + EnvironmentID + `"}`,
		},
		{
			name: "project-level key", level: ProjectLevel,
			want: `{"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID +
				`", "environment_id": null}`,
		},
		{
			name: "organization-level key", level: OrganizationLevel,
			want: `{"organization_id": "` + OrganizationID + `", "project_id": null,
				"environment_id": null}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t)
			m.SetKeyLevel(tt.level)

			wantObject(t, send(t, m, http.MethodGet, scopePath, "", http.StatusOK), tt.want)
		})
	}
}

// TestScopeLookups reads the fake's projects and the environments of ProjectID by
// key, by ID with and without dashes, and objects the fake does not know, and
// checks that the reads, which name any project or environment, do not fail the
// test as a path outside the fake's project and environment would.
func TestScopeLookups(t *testing.T) {
	project := `{"key": "` + ProjectKey + `", "id": "` + ProjectID + `", "organization_id": "` +
		OrganizationID + `", "name": "` + ProjectKey + `", "created_at": "` + timestamp +
		`", "updated_at": "` + timestamp + `"}`
	otherProject := strings.NewReplacer(ProjectKey, OtherProjectKey, ProjectID,
		OtherProjectID).Replace(project)
	environment := `{"key": "` + EnvironmentKey + `", "id": "` + EnvironmentID +
		`", "organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID +
		`", "name": "` + EnvironmentKey + `", "created_at": "` + timestamp +
		`", "updated_at": "` + timestamp + `"}`
	otherEnvironment := strings.NewReplacer(EnvironmentKey, OtherEnvironmentKey,
		EnvironmentID, OtherEnvironmentID).Replace(environment)
	tests := []struct {
		name string
		path string
		// want is the object the fake answers with, or "" for a 404.
		want string
		// wantMessage is the message of a 404.
		wantMessage string
	}{
		{name: "project by key", path: "/v2/projects/" + ProjectKey, want: project},
		{name: "project by ID", path: "/v2/projects/" + ProjectID, want: project},
		{
			name: "project by ID with dashes", path: "/v2/projects/" + dashedID(ProjectID),
			want: project,
		},
		{name: "other project", path: "/v2/projects/" + OtherProjectKey, want: otherProject},
		{
			name: "unknown project", path: "/v2/projects/missing",
			wantMessage: "project not found",
		},
		{
			name: "environment by key", path: "/v2/projects/" + ProjectID + "/envs/" +
				EnvironmentKey, want: environment,
		},
		{
			name: "environment by ID in the project by key", path: "/v2/projects/" + ProjectKey +
				"/envs/" + strings.ToUpper(EnvironmentID), want: environment,
		},
		{
			name: "other environment", path: "/v2/projects/" + ProjectID + "/envs/" +
				OtherEnvironmentID, want: otherEnvironment,
		},
		{
			name: "unknown environment", path: "/v2/projects/" + ProjectID + "/envs/missing",
			wantMessage: "environment not found",
		},
		{
			name: "environment of the other project", path: "/v2/projects/" + OtherProjectID +
				"/envs/" + EnvironmentKey, wantMessage: "environment not found",
		},
		{
			name: "environment of an unknown project", path: "/v2/projects/missing/envs/" +
				EnvironmentKey, wantMessage: "project not found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, ScopeLookups)

			if tt.want == "" {
				wantFields(t, send(t, m, http.MethodGet, tt.path, "", http.StatusNotFound),
					`{"error_code": "NOT_FOUND", "message": "`+tt.wantMessage+`"}`)
				return
			}
			got := send(t, m, http.MethodGet, tt.path, "", http.StatusOK)
			wantObject(t, got, tt.want)
			wantIDFields(t, tt.name, got)
		})
	}
}

// TestPathTakesTheProjectAndEnvironmentByKey checks that the fake, as the API does,
// serves a path that names its project and environment by key as by ID.
func TestPathTakesTheProjectAndEnvironmentByKey(t *testing.T) {
	m := New(t, Tenants)
	send(t, m, http.MethodPost, tenantsPath, `{"key": "acme", "name": "Acme"}`, http.StatusOK)

	for _, path := range []string{
		"/v2/facts/" + ProjectKey + "/" + EnvironmentKey + "/tenants/acme",
		"/v2/facts/" + ProjectID + "/" + EnvironmentKey + "/tenants/acme",
		"/v2/facts/" + ProjectKey + "/" + EnvironmentID + "/tenants/acme",
	} {
		wantFields(t, send(t, m, http.MethodGet, path, "", http.StatusOK), `{"key": "acme"}`)
	}
}

// TestRequestsUnder checks that RequestsUnder returns the requests with the method
// and a path under the prefix, oldest first, and no other.
func TestRequestsUnder(t *testing.T) {
	m := New(t, ScopeLookups)
	for _, path := range []string{"/v2/projects/" + ProjectKey, scopePath,
		"/v2/projects/" + ProjectID + "/envs/" + EnvironmentKey} {
		send(t, m, http.MethodGet, path, "", http.StatusOK)
	}

	var got []string
	for _, r := range m.RequestsUnder(http.MethodGet, "/v2/projects/") {
		got = append(got, r.Path)
	}
	want := []string{"/v2/projects/" + ProjectKey,
		"/v2/projects/" + ProjectID + "/envs/" + EnvironmentKey}
	if !slices.Equal(got, want) {
		t.Errorf("RequestsUnder(GET, /v2/projects/) paths = %q, want %q", got, want)
	}
	if got := m.RequestsUnder(http.MethodPost, "/v2/projects/"); len(got) != 0 {
		t.Errorf("RequestsUnder(POST, /v2/projects/) = %d requests, want none", len(got))
	}
}

const projectsPath = "/v2/projects"

// TestProjectState creates projects, reads them by key and by ID in either form,
// updates one and deletes them: the key of a project, a built-in one included, is
// refused, a PATCH overwrites only the fields it has, and a project that is gone is
// not found.
func TestProjectState(t *testing.T) {
	m := New(t, Projects)

	created := send(t, m, http.MethodPost, projectsPath, `{"key": "billing",
		"name": "Billing", "description": "Invoices", "urn_namespace": "billing-ns",
		"initial_environments": []}`, http.StatusOK)
	send(t, m, http.MethodPost, projectsPath, `{"key": "ledger", "name": "Ledger",
		"initial_environments": []}`, http.StatusOK)

	billing := `{"id": "` + ObjectID(1) + `", "key": "billing", "name": "Billing",
		"description": "Invoices", "urn_namespace": "billing-ns", "settings": {},
		"active_policy_repo_id": null, "organization_id": "` + OrganizationID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"}`
	wantObject(t, created, billing)
	wantIDFields(t, "the created project", created)
	for _, path := range []string{
		projectsPath + "/billing", projectsPath + "/" + ObjectID(1),
		projectsPath + "/" + strings.ToUpper(dashedID(ObjectID(1))),
	} {
		wantObject(t, send(t, m, http.MethodGet, path, "", http.StatusOK), billing)
	}
	wantFields(t, send(t, m, http.MethodGet, projectsPath+"/ledger", "", http.StatusOK),
		`{"id": "`+ObjectID(2)+`", "description": null, "urn_namespace": null}`)
	send(t, m, http.MethodGet, projectsPath+"/missing", "", http.StatusNotFound)
	for _, key := range []string{"billing", ProjectKey, OtherProjectKey} {
		wantFields(t, send(t, m, http.MethodPost, projectsPath, `{"key": "`+key+`",
			"name": "Again", "initial_environments": []}`, http.StatusConflict),
			`{"error_code": "DUPLICATE_ENTITY"}`)
	}
	wantStoredKeys(t, m, "projects/billing", "projects/ledger")

	wantObject(t, send(t, m, http.MethodPatch, projectsPath+"/billing", `{
		"name": "Payments", "description": null}`, http.StatusOK),
		strings.NewReplacer(`"Billing"`, `"Payments"`, `"Invoices"`, `null`).Replace(billing))
	wantFields(t, send(t, m, http.MethodPatch, projectsPath+"/"+ObjectID(1), `{
		"description": "Kept name"}`, http.StatusOK), `{"name": "Payments",
		"description": "Kept name", "urn_namespace": "billing-ns"}`)

	send(t, m, http.MethodDelete, projectsPath+"/"+ObjectID(1), "", http.StatusNoContent)
	send(t, m, http.MethodGet, projectsPath+"/billing", "", http.StatusNotFound)
	send(t, m, http.MethodPatch, projectsPath+"/billing", `{"name": "Gone"}`,
		http.StatusNotFound)
	send(t, m, http.MethodDelete, projectsPath+"/billing", "", http.StatusNotFound)
	wantStoredKeys(t, m, "projects/ledger")
}

// TestProjectDeleteDeletesItsEnvironments creates environments in a project that
// Projects created, which it names by key and by ID, and in the fake's project,
// deletes the first project, and checks that its environments went with it and the
// other stayed.
func TestProjectDeleteDeletesItsEnvironments(t *testing.T) {
	m := New(t, Projects, Environments)
	send(t, m, http.MethodPost, projectsPath, `{"key": "billing", "name": "Billing",
		"initial_environments": []}`, http.StatusOK)
	for _, environment := range []struct{ project, key string }{
		{"billing", "dev"}, {ObjectID(1), "staging"}, {ProjectKey, "dev"},
	} {
		send(t, m, http.MethodPost, projectsPath+"/"+environment.project+"/envs",
			`{"key": "`+environment.key+`", "name": "Env"}`, http.StatusOK)
	}
	wantFields(t, send(t, m, http.MethodGet, projectsPath+"/billing/envs/staging", "",
		http.StatusOK), `{"project_id": "`+ObjectID(1)+`"}`)
	wantStoredKeys(t, m, "environments/billing:dev", "environments/billing:staging",
		"environments/"+ProjectKey+":dev", "projects/billing")

	send(t, m, http.MethodDelete, projectsPath+"/billing", "", http.StatusNoContent)

	wantStoredKeys(t, m, "environments/"+ProjectKey+":dev")
	wantFields(t, send(t, m, http.MethodGet, projectsPath+"/billing/envs/dev", "",
		http.StatusNotFound), `{"message": "project not found"}`)
}

// TestProjectBuiltIns reads the projects the fake keeps without storing them,
// through Projects as through ScopeLookups, and checks that an update or a delete
// of one fails the test.
func TestProjectBuiltIns(t *testing.T) {
	rec := &errorRecorder{TB: t}
	m := New(rec, Projects)

	wantFields(t, send(t, m, http.MethodGet, projectsPath+"/"+ProjectKey, "",
		http.StatusOK), `{"id": "`+ProjectID+`"}`)
	wantFields(t, send(t, m, http.MethodGet, projectsPath+"/"+OtherProjectID, "",
		http.StatusOK), `{"key": "`+OtherProjectKey+`"}`)
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("reads of the built-in projects failed the test: %q", got)
	}

	for _, request := range []struct{ method, body, what string }{
		{http.MethodPatch, `{"name": "Renamed"}`, "updates"},
		{http.MethodDelete, "", "deletes"},
	} {
		send(t, m, request.method, projectsPath+"/"+ProjectKey, request.body,
			http.StatusNotImplemented)
		got := rec.take()
		want := "the request " + request.what + " a project the fake only reads"
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("%s of a built-in project: test errors = %q, want one containing %q",
				request.method, got, want)
		}
	}
	wantStoredKeys(t, m)
}

// TestProjectBodyErrors sends bodies the API rejects, and bodies with fields the
// fake does not model, and checks that none changes what the fake stores.
func TestProjectBodyErrors(t *testing.T) {
	billingPath := projectsPath + "/billing"
	tests := []struct {
		name, method, path, body string
		wantStatus               int
		// wantTestError is in the test error the request causes, or "" for none.
		wantTestError string
	}{
		{
			name: "key missing", method: http.MethodPost, path: projectsPath,
			body:       `{"name": "Ledger", "initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "key with a dot", method: http.MethodPost, path: projectsPath,
			body:       `{"key": "a.b", "name": "Ledger", "initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "name missing", method: http.MethodPost, path: projectsPath,
			body:       `{"key": "ledger", "initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "name null", method: http.MethodPatch, path: billingPath,
			body: `{"name": null}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "description not a string", method: http.MethodPatch, path: billingPath,
			body: `{"description": 1}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "URN namespace too short", method: http.MethodPost, path: projectsPath,
			body: `{"key": "ledger", "name": "Ledger", "urn_namespace": "l",
				"initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "URN namespace in upper case", method: http.MethodPost, path: projectsPath,
			body: `{"key": "ledger", "name": "Ledger", "urn_namespace": "Ledger",
				"initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "URN namespace not a string", method: http.MethodPost, path: projectsPath,
			body: `{"key": "ledger", "name": "Ledger", "urn_namespace": 1,
				"initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "URN namespace in an update", method: http.MethodPatch, path: billingPath,
			body: `{"urn_namespace": "billing"}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "key in an update", method: http.MethodPatch, path: billingPath,
			body: `{"key": "payments"}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown field", method: http.MethodPost, path: projectsPath,
			body: `{"key": "ledger", "name": "Ledger", "color": "red",
				"initial_environments": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "default environments", method: http.MethodPost, path: projectsPath,
			body:          `{"key": "ledger", "name": "Ledger"}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "the body does not set initial_environments to []",
		},
		{
			name: "initial environments", method: http.MethodPost, path: projectsPath,
			body: `{"key": "ledger", "name": "Ledger",
				"initial_environments": [{"key": "dev", "name": "Development"}]}`,
			wantStatus:    http.StatusNotImplemented,
			wantTestError: "the body does not set initial_environments to []",
		},
		{
			name: "settings", method: http.MethodPost, path: projectsPath,
			body: `{"key": "ledger", "name": "Ledger", "settings": {},
				"initial_environments": []}`,
			wantStatus: http.StatusNotImplemented, wantTestError: "the body sets settings",
		},
		{
			name: "active policy repo", method: http.MethodPatch, path: billingPath,
			body: `{"active_policy_repo_id": null}`, wantStatus: http.StatusNotImplemented,
			wantTestError: "the body sets active_policy_repo_id",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, Projects)
			send(t, m, http.MethodPost, projectsPath, `{"key": "billing", "name": "Billing",
				"initial_environments": []}`, http.StatusOK)

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			got := rec.take()
			switch {
			case tt.wantTestError == "" && len(got) != 0:
				t.Errorf("test errors = %q, want none", got)
			case tt.wantTestError != "" &&
				(len(got) != 1 || !strings.Contains(got[0], tt.wantTestError)):
				t.Errorf("test errors = %q, want one containing %q", got, tt.wantTestError)
			}
			wantObject(t, send(t, m, http.MethodGet, billingPath, "", http.StatusOK),
				`{"id": "`+ObjectID(1)+`", "key": "billing", "name": "Billing",
				"description": null, "urn_namespace": null, "settings": {},
				"active_policy_repo_id": null, "organization_id": "`+OrganizationID+`",
				"created_at": "`+timestamp+`", "updated_at": "`+timestamp+`"}`)
			wantStoredKeys(t, m, "projects/billing")
		})
	}
}
