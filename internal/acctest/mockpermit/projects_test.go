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
