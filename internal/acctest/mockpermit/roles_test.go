package mockpermit

import (
	"net/http"
	"reflect"
	"testing"
)

const rolesPath = schemaPath + "/roles"

func TestRoleState(t *testing.T) {
	m := New(t, Roles)

	created := send(t, m, http.MethodPost, rolesPath,
		`{"key": "editor", "name": "Editor", "description": "d", "permissions": ["doc:read"]}`,
		http.StatusOK)

	wantRole := `{
		"id": "` + ObjectID(1) + `", "key": "editor", "name": "Editor", "description": "d",
		"permissions": ["doc:read"], "extends": [],
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantRole)
	if _, ok := created["granted_to"]; ok {
		t.Errorf("a top-level role has granted_to: %v", created)
	}
	wantFields(t, send(t, m, http.MethodGet, rolesPath+"/editor", "", http.StatusOK), wantRole)
	wantFields(t, send(t, m, http.MethodGet, rolesPath+"/"+ObjectID(1), "", http.StatusOK),
		wantRole)
	send(t, m, http.MethodPost, rolesPath, `{"key": "editor", "name": "Again"}`,
		http.StatusConflict)
	send(t, m, http.MethodPost, rolesPath, `{"name": "No key"}`, http.StatusUnprocessableEntity)
	send(t, m, http.MethodGet, rolesPath+"/missing", "", http.StatusNotFound)

	updated := send(t, m, http.MethodPatch, rolesPath+"/editor",
		`{"name": "Chief editor", "extends": ["viewer"]}`, http.StatusOK)
	wantFields(t, updated, `{"name": "Chief editor", "description": "d", "extends": ["viewer"],
		"permissions": ["doc:read"]}`)

	assigned := send(t, m, http.MethodPost, rolesPath+"/editor/permissions",
		`{"permissions": ["doc:write", "doc:read", "doc:delete"]}`, http.StatusOK)
	wantFields(t, assigned, `{"permissions": ["doc:read", "doc:write", "doc:delete"]}`)
	removed := send(t, m, http.MethodDelete, rolesPath+"/"+ObjectID(1)+"/permissions",
		`{"permissions": ["doc:read", "doc:share"]}`, http.StatusOK)
	wantFields(t, removed, `{"permissions": ["doc:write", "doc:delete"]}`)
	wantFields(t, send(t, m, http.MethodGet, rolesPath+"/editor", "", http.StatusOK),
		`{"name": "Chief editor", "permissions": ["doc:write", "doc:delete"]}`)
	send(t, m, http.MethodPost, rolesPath+"/editor/permissions", `{"permissions": "doc:read"}`,
		http.StatusUnprocessableEntity)
	send(t, m, http.MethodPost, rolesPath+"/missing/permissions", `{"permissions": []}`,
		http.StatusNotFound)
	wantStoredKeys(t, m, "roles/editor")

	send(t, m, http.MethodDelete, rolesPath+"/editor", "", http.StatusNoContent)

	wantStoredKeys(t, m)
	send(t, m, http.MethodGet, rolesPath+"/editor", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, rolesPath+"/editor", "", http.StatusNotFound)
}

func TestResourceRoleState(t *testing.T) {
	m := New(t, Resources, Roles, ResourceRoles)
	documentRoles := resourcesPath + "/document/roles"
	send(t, m, http.MethodPost, documentRoles, `{"key": "editor", "name": "Editor"}`,
		http.StatusNotFound)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "folder", "name": "Folder",
		"actions": {}}`, http.StatusOK)

	created := send(t, m, http.MethodPost, documentRoles,
		`{"key": "editor", "name": "Editor", "permissions": ["read"], "extends": []}`,
		http.StatusOK)

	wantRole := `{
		"id": "` + ObjectID(4) + `", "key": "editor", "name": "Editor",
		"permissions": ["read"], "extends": [],
		"resource": "document", "resource_id": "` + ObjectID(1) + `",
		"granted_to": {"id": "` + ObjectID(4) + `", "users_with_role": [],
			"when": {"no_direct_roles_on_object": false}},
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantRole)
	wantFields(t, send(t, m, http.MethodGet, documentRoles+"/editor", "", http.StatusOK), wantRole)
	byID := resourcesPath + "/" + ObjectID(1) + "/roles/" + ObjectID(4)
	wantFields(t, send(t, m, http.MethodGet, byID, "", http.StatusOK), wantRole)
	send(t, m, http.MethodGet, resourcesPath+"/folder/roles/editor", "", http.StatusNotFound)
	send(t, m, http.MethodGet, resourcesPath+"/folder/roles/"+ObjectID(4), "", http.StatusNotFound)
	send(t, m, http.MethodGet, rolesPath+"/editor", "", http.StatusNotFound)
	send(t, m, http.MethodPost, documentRoles, `{"key": "editor", "name": "Again"}`,
		http.StatusConflict)
	send(t, m, http.MethodPost, resourcesPath+"/folder/roles", `{"key": "editor", "name": "E"}`,
		http.StatusOK)
	wantStoredKeys(t, m, "resource_roles/document:editor", "resource_roles/folder:editor",
		"resources/document", "resources/folder")

	send(t, m, http.MethodPatch, documentRoles+"/editor", `{"description": "d"}`, http.StatusOK)
	send(t, m, http.MethodPost, documentRoles+"/editor/permissions", `{"permissions": ["write"]}`,
		http.StatusOK)
	send(t, m, http.MethodDelete, documentRoles+"/editor/permissions", `{"permissions": ["read"]}`,
		http.StatusOK)

	wantFields(t, send(t, m, http.MethodGet, documentRoles+"/editor", "", http.StatusOK),
		`{"description": "d", "permissions": ["write"]}`)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/folder/roles/editor", "",
		http.StatusOK), `{"permissions": [], "resource": "folder"}`)

	send(t, m, http.MethodDelete, documentRoles+"/editor", "", http.StatusNoContent)

	wantStoredKeys(t, m, "resource_roles/folder:editor", "resources/document", "resources/folder")
	send(t, m, http.MethodGet, documentRoles+"/editor", "", http.StatusNotFound)
}

// TestRolesListActionGroups checks that a resource role lists the action groups it
// grants after its actions, however it was given them, and that a top-level role
// lists a group it grants as resource:group, as stored.
func TestRolesListActionGroups(t *testing.T) {
	m := New(t, Resources, Roles, ResourceRoles)
	documentRoles := resourcesPath + "/document/roles"
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}, "write": {"name": "Write"}}}`, http.StatusOK)
	m.AddActionGroup("document", "editors", "read", "write")
	m.AddActionGroup("document", "readers", "read")

	created := send(t, m, http.MethodPost, documentRoles,
		`{"key": "editor", "name": "Editor", "permissions": ["editors", "read"]}`,
		http.StatusOK)

	wantFields(t, created, `{"permissions": ["read", "editors"]}`)
	wantFields(t, send(t, m, http.MethodGet, documentRoles+"/editor", "", http.StatusOK),
		`{"permissions": ["read", "editors"]}`)
	wantFields(t, send(t, m, http.MethodPost, documentRoles+"/editor/permissions",
		`{"permissions": ["readers", "write"]}`, http.StatusOK),
		`{"permissions": ["read", "write", "editors", "readers"]}`)
	wantFields(t, send(t, m, http.MethodDelete, documentRoles+"/editor/permissions",
		`{"permissions": ["editors"]}`, http.StatusOK),
		`{"permissions": ["read", "write", "readers"]}`)

	send(t, m, http.MethodPost, rolesPath, `{"key": "manager", "name": "Manager",
		"permissions": ["document:editors", "document:read"]}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, rolesPath+"/manager", "", http.StatusOK),
		`{"permissions": ["document:editors", "document:read"]}`)
}

func TestRoleRequestErrors(t *testing.T) {
	documentRoles := resourcesPath + "/document/roles"
	tests := []struct {
		name, method, path, body string
	}{
		{name: "create without name", method: http.MethodPost, path: rolesPath, body: `{"key": "e"}`},
		{
			name: "create with an unknown field", method: http.MethodPost, path: rolesPath,
			body: `{"key": "e", "name": "E", "tier": 1}`,
		},
		{
			name: "create with attributes not an object", method: http.MethodPost, path: rolesPath,
			body: `{"key": "e", "name": "E", "attributes": []}`,
		},
		{
			name: "resource role create with a field of top-level roles", method: http.MethodPost,
			path: documentRoles, body: `{"key": "e", "name": "E", "v1compat_is_built_in": false}`,
		},
		{
			name: "update with a key", method: http.MethodPatch, path: rolesPath + "/viewer",
			body: `{"key": "boss"}`,
		},
		{
			name: "update with an unknown field", method: http.MethodPatch,
			path: rolesPath + "/viewer", body: `{"tier": 1}`,
		},
		{
			name: "resource role update with a field of top-level roles", method: http.MethodPatch,
			path: documentRoles + "/reader", body: `{"v1compat_settings": {}}`,
		},
		{
			name: "assign with an unknown field", method: http.MethodPost,
			path: rolesPath + "/viewer/permissions", body: `{"permissions": [], "extends": []}`,
		},
		{
			name: "remove with an unknown field", method: http.MethodDelete,
			path: documentRoles + "/reader/permissions", body: `{"permissions": [], "extends": []}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, Resources, Roles, ResourceRoles)
			send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
				"actions": {"read": {"name": "Read"}}}`, http.StatusOK)
			viewer := send(t, m, http.MethodPost, rolesPath,
				`{"key": "viewer", "name": "Viewer", "permissions": ["document:read"]}`,
				http.StatusOK)
			reader := send(t, m, http.MethodPost, documentRoles,
				`{"key": "reader", "name": "Reader", "permissions": ["read"]}`, http.StatusOK)

			send(t, m, tt.method, tt.path, tt.body, http.StatusUnprocessableEntity)

			wantStoredKeys(t, m, "resource_roles/document:reader", "resources/document",
				"roles/viewer")
			for path, before := range map[string]map[string]any{
				rolesPath + "/viewer": viewer, documentRoles + "/reader": reader,
			} {
				if after := send(t, m, http.MethodGet, path, "", http.StatusOK); !reflect.DeepEqual(
					after, before) {
					t.Errorf("%s after the rejected request = %v, want it unchanged: %v", path,
						after, before)
				}
			}
		})
	}
}
