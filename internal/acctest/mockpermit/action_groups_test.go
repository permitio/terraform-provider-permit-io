package mockpermit

import (
	"net/http"
	"testing"
)

const documentGroupsPath = resourcesPath + "/document/action_groups"

// newDocumentServer starts a fake that serves resources, roles and action groups,
// with the document resource, whose actions are read, write and share, and with
// IDs 1 to 4.
func newDocumentServer(t *testing.T, rec *errorRecorder) *Server {
	t.Helper()
	m := New(rec, Resources, Roles, ResourceRoles, ResourceActionGroups)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}, "write": {"name": "Write"},
		"share": {"name": "Share"}}}`, http.StatusOK)
	return m
}

// TestActionGroupState checks that an action group is created, read, updated and
// deleted the way the API does it: the actions are stored by key in key order, the
// group and its resource are found by key or ID, a PATCH overwrites the fields it
// has, nulls included, and replaces the actions only when it has them, and the
// resource lists its groups in action_groups. A resource's delete takes its groups
// with it.
func TestActionGroupState(t *testing.T) {
	m := newDocumentServer(t, &errorRecorder{TB: t})

	created := send(t, m, http.MethodPost, documentGroupsPath, `{"key": "editors",
		"name": "Editors", "description": "d", "attributes": {"tier": 2},
		"actions": ["write", "`+ObjectID(2)+`"]}`, http.StatusOK)

	wantGroup := `{
		"id": "` + ObjectID(5) + `", "key": "editors", "name": "Editors",
		"description": "d", "attributes": {"tier": 2}, "actions": ["read", "write"],
		"resource_id": "` + ObjectID(1) + `",
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantGroup)
	for _, path := range []string{
		documentGroupsPath + "/editors",
		resourcesPath + "/" + ObjectID(1) + "/action_groups/" + dashedID(ObjectID(5)),
	} {
		wantFields(t, send(t, m, http.MethodGet, path, "", http.StatusOK), wantGroup)
	}
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		`{"action_groups": {"editors": ["read", "write"]}}`)

	updated := send(t, m, http.MethodPatch, documentGroupsPath+"/editors",
		`{"name": "Writers", "description": null, "attributes": null, "actions": ["share"]}`,
		http.StatusOK)
	wantFields(t, updated, `{"name": "Writers", "description": null, "attributes": null,
		"actions": ["share"]}`)
	kept := send(t, m, http.MethodPatch, documentGroupsPath+"/editors",
		`{"description": "e"}`, http.StatusOK)
	wantFields(t, kept, `{"name": "Writers", "description": "e", "actions": ["share"]}`)
	cleared := send(t, m, http.MethodPatch, documentGroupsPath+"/editors",
		`{"actions": []}`, http.StatusOK)
	wantFields(t, cleared, `{"actions": []}`)

	send(t, m, http.MethodPost, documentGroupsPath,
		`{"key": "readers", "name": "Readers"}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, documentGroupsPath+"/readers", "", http.StatusOK),
		`{"description": null, "attributes": null, "actions": []}`)
	send(t, m, http.MethodDelete, documentGroupsPath+"/readers", "", http.StatusNoContent)
	send(t, m, http.MethodGet, documentGroupsPath+"/readers", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, documentGroupsPath+"/readers", "", http.StatusNotFound)
	wantStoredKeys(t, m, "resource_action_groups/document:editors", "resources/document")

	send(t, m, http.MethodDelete, resourcesPath+"/document", "", http.StatusNoContent)
	wantStoredKeys(t, m)
	send(t, m, http.MethodGet, documentGroupsPath+"/editors", "", http.StatusNotFound)
}

// TestActionGroupRejectedRequests checks that the fake answers a request the API
// rejects with the API's status and changes nothing, and that it fails the test on
// a request whose effect on the API is unconfirmed.
func TestActionGroupRejectedRequests(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		wantStatus               int
	}{
		{"create without a name", http.MethodPost, documentGroupsPath,
			`{"key": "readers"}`, http.StatusUnprocessableEntity},
		{"create with a key the spec does not allow", http.MethodPost, documentGroupsPath,
			`{"key": "read ers", "name": "R"}`, http.StatusUnprocessableEntity},
		{"create with an unknown field", http.MethodPost, documentGroupsPath,
			`{"key": "readers", "name": "R", "resource": "document"}`,
			http.StatusUnprocessableEntity},
		{"create with attributes that are not an object", http.MethodPost, documentGroupsPath,
			`{"key": "readers", "name": "R", "attributes": [1]}`, http.StatusUnprocessableEntity},
		{"create with a description that is not a string", http.MethodPost, documentGroupsPath,
			`{"key": "readers", "name": "R", "description": 1}`, http.StatusUnprocessableEntity},
		{"create with a name that is not a string", http.MethodPost, documentGroupsPath,
			`{"key": "readers", "name": 1}`, http.StatusUnprocessableEntity},
		{"create with actions that are not strings", http.MethodPost, documentGroupsPath,
			`{"key": "readers", "name": "R", "actions": [1]}`, http.StatusUnprocessableEntity},
		{"create with the key of an action", http.MethodPost, documentGroupsPath,
			`{"key": "read", "name": "R"}`, http.StatusConflict},
		{"create with the key of a group", http.MethodPost, documentGroupsPath,
			`{"key": "editors", "name": "E"}`, http.StatusConflict},
		{"create with an unknown action", http.MethodPost, documentGroupsPath,
			`{"key": "readers", "name": "R", "actions": ["list"]}`, http.StatusNotFound},
		{"create on an unknown resource", http.MethodPost,
			resourcesPath + "/folder/action_groups", `{"key": "readers", "name": "R"}`,
			http.StatusNotFound},
		{"update with an unknown field", http.MethodPatch, documentGroupsPath + "/editors",
			`{"key": "writers"}`, http.StatusUnprocessableEntity},
		{"update with an unknown action", http.MethodPatch, documentGroupsPath + "/editors",
			`{"actions": ["read", "list"]}`, http.StatusNotFound},
		{"update an unknown group", http.MethodPatch, documentGroupsPath + "/readers",
			`{"name": "R"}`, http.StatusNotFound},
		{"update a group of an unknown resource", http.MethodPatch,
			resourcesPath + "/folder/action_groups/editors", `{"name": "R"}`,
			http.StatusNotFound},
		{"update with a null name", http.MethodPatch, documentGroupsPath + "/editors",
			`{"name": null}`, http.StatusNotImplemented},
		{"update with null actions", http.MethodPatch, documentGroupsPath + "/editors",
			`{"actions": null}`, http.StatusNotImplemented},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newDocumentServer(t, rec)
			before := send(t, m, http.MethodPost, documentGroupsPath,
				`{"key": "editors", "name": "Editors", "actions": ["read", "write"]}`,
				http.StatusOK)

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			if tt.wantStatus == http.StatusNotImplemented {
				wantUnconfirmed(t, rec, "null")
			} else if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none for a request the API rejects", got)
			}
			wantStoredKeys(t, m, "resource_action_groups/document:editors", "resources/document")
			after := send(t, m, http.MethodGet, documentGroupsPath+"/editors", "", http.StatusOK)
			wantFields(t, after, `{"name": "Editors", "actions": ["read", "write"]}`)
			if after["id"] != before["id"] {
				t.Errorf("the group's ID changed from %v to %v", before["id"], after["id"])
			}
		})
	}
}

// TestActionGroupDeleteWhileGranted checks that the fake fails the test on deleting
// an action group that a role of its resource or a top-level role still grants,
// keeping the group, and deletes it once no role grants it.
func TestActionGroupDeleteWhileGranted(t *testing.T) {
	tests := []struct {
		name, rolePath, role, revoke string
	}{
		{
			name: "resource role", rolePath: resourcesPath + "/document/roles",
			role:   `{"key": "editor", "name": "E", "permissions": ["read", "editors"]}`,
			revoke: resourcesPath + "/document/roles/editor/permissions",
		},
		{
			name: "top-level role", rolePath: rolesPath,
			role: `{"key": "editor", "name": "E",
				"permissions": ["document:read", "document:editors"]}`,
			revoke: rolesPath + "/editor/permissions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newDocumentServer(t, rec)
			send(t, m, http.MethodPost, documentGroupsPath,
				`{"key": "editors", "name": "Editors", "actions": ["write"]}`, http.StatusOK)
			send(t, m, http.MethodPost, tt.rolePath, tt.role, http.StatusOK)

			send(t, m, http.MethodDelete, documentGroupsPath+"/editors", "",
				http.StatusNotImplemented)
			wantUnconfirmed(t, rec, "editor still grants the action group")
			send(t, m, http.MethodGet, documentGroupsPath+"/editors", "", http.StatusOK)

			permission := "editors"
			if tt.rolePath == rolesPath {
				permission = "document:editors"
			}
			send(t, m, http.MethodDelete, tt.revoke, `{"permissions": ["`+permission+`"]}`,
				http.StatusOK)
			send(t, m, http.MethodDelete, documentGroupsPath+"/editors", "",
				http.StatusNoContent)
			if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none once no role grants the group", got)
			}
		})
	}
}
