package mockpermit

import (
	"net/http"
	"reflect"
	"testing"
)

const rolesPath = schemaPath + "/roles"

func TestRoleState(t *testing.T) {
	m := New(t, Resources, Roles)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "doc", "name": "Doc", "actions": {
		"delete": {"name": "D"}, "read": {"name": "R"}, "share": {"name": "S"},
		"write": {"name": "W"}}}`, http.StatusOK)
	editorID := ObjectID(6)

	created := send(t, m, http.MethodPost, rolesPath,
		`{"key": "editor", "name": "Editor", "description": "d", "permissions": ["doc:read"]}`,
		http.StatusOK)

	wantRole := `{
		"id": "` + editorID + `", "key": "editor", "name": "Editor", "description": "d",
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
	wantFields(t, send(t, m, http.MethodGet, rolesPath+"/"+editorID, "", http.StatusOK),
		wantRole)
	send(t, m, http.MethodPost, rolesPath, `{"key": "editor", "name": "Again"}`,
		http.StatusConflict)
	send(t, m, http.MethodPost, rolesPath, `{"name": "No key"}`, http.StatusUnprocessableEntity)
	send(t, m, http.MethodGet, rolesPath+"/missing", "", http.StatusNotFound)
	send(t, m, http.MethodPost, rolesPath, `{"key": "viewer", "name": "Viewer"}`, http.StatusOK)

	updated := send(t, m, http.MethodPatch, rolesPath+"/editor",
		`{"name": "Chief editor", "extends": ["viewer"]}`, http.StatusOK)
	wantFields(t, updated, `{"name": "Chief editor", "description": "d", "extends": ["viewer"],
		"permissions": ["doc:read"]}`)

	assigned := send(t, m, http.MethodPost, rolesPath+"/editor/permissions",
		`{"permissions": ["doc:write", "doc:read", "doc:delete"]}`, http.StatusOK)
	wantFields(t, assigned, `{"permissions": ["doc:read", "doc:write", "doc:delete"]}`)
	removed := send(t, m, http.MethodDelete, rolesPath+"/"+editorID+"/permissions",
		`{"permissions": ["doc:read", "doc:share"]}`, http.StatusOK)
	wantFields(t, removed, `{"permissions": ["doc:write", "doc:delete"]}`)
	wantFields(t, send(t, m, http.MethodGet, rolesPath+"/editor", "", http.StatusOK),
		`{"name": "Chief editor", "permissions": ["doc:write", "doc:delete"]}`)
	send(t, m, http.MethodPost, rolesPath+"/editor/permissions", `{"permissions": "doc:read"}`,
		http.StatusUnprocessableEntity)
	send(t, m, http.MethodPost, rolesPath+"/missing/permissions", `{"permissions": []}`,
		http.StatusNotFound)
	wantStoredKeys(t, m, "resources/doc", "roles/editor", "roles/viewer")

	send(t, m, http.MethodDelete, rolesPath+"/editor", "", http.StatusNoContent)

	wantStoredKeys(t, m, "resources/doc", "roles/viewer")
	send(t, m, http.MethodGet, rolesPath+"/editor", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, rolesPath+"/editor", "", http.StatusNotFound)
}

func TestResourceRoleState(t *testing.T) {
	m := New(t, Resources, Roles, ResourceRoles)
	documentRoles := resourcesPath + "/document/roles"
	send(t, m, http.MethodPost, documentRoles, `{"key": "editor", "name": "Editor"}`,
		http.StatusNotFound)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}, "write": {"name": "Write"}}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "folder", "name": "Folder",
		"actions": {}}`, http.StatusOK)
	editorID := ObjectID(5)

	created := send(t, m, http.MethodPost, documentRoles,
		`{"key": "editor", "name": "Editor", "permissions": ["read"], "extends": []}`,
		http.StatusOK)

	wantRole := `{
		"id": "` + editorID + `", "key": "editor", "name": "Editor",
		"permissions": ["read"], "extends": [],
		"resource": "document", "resource_id": "` + ObjectID(1) + `",
		"granted_to": null,
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantRole)
	wantFields(t, send(t, m, http.MethodGet, documentRoles+"/editor", "", http.StatusOK), wantRole)
	byID := resourcesPath + "/" + ObjectID(1) + "/roles/" + editorID
	wantFields(t, send(t, m, http.MethodGet, byID, "", http.StatusOK), wantRole)
	send(t, m, http.MethodGet, resourcesPath+"/folder/roles/editor", "", http.StatusNotFound)
	send(t, m, http.MethodGet, resourcesPath+"/folder/roles/"+editorID, "", http.StatusNotFound)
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
			name: "create with a space in the key", method: http.MethodPost, path: rolesPath,
			body: `{"key": "a b", "name": "E"}`,
		},
		{
			name: "resource role create with a dot in the key", method: http.MethodPost,
			path: documentRoles, body: `{"key": "a.b", "name": "E"}`,
		},
		{
			name: "create with an unknown field", method: http.MethodPost, path: rolesPath,
			body: `{"key": "e", "name": "E", "tier": 1}`,
		},
		{
			name: "create with attributes not an object", method: http.MethodPost, path: rolesPath,
			body: `{"key": "e", "name": "E", "attributes": []}`,
		},
		{
			name: "update with attributes not an object", method: http.MethodPatch,
			path: rolesPath + "/viewer", body: `{"attributes": "gold"}`,
		},
		{
			name: "resource role update with attributes not an object", method: http.MethodPatch,
			path: documentRoles + "/reader", body: `{"attributes": [1]}`,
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

// TestRoleReferenceErrors checks that a role's permissions must name an action or
// action group, by key on a role of a resource and as resource:key on a top-level
// role, and that the roles it extends must exist in the same scope. The fake
// answers 422 for a reference to nothing, and fails the test, rather than guess,
// on a form or a cycle whose API answer is unconfirmed.
func TestRoleReferenceErrors(t *testing.T) {
	documentRoles := resourcesPath + "/document/roles"
	tests := []struct {
		name, method, path, body string
		// wantUnconfirmed is what the test error names when the fake fails the
		// test instead of answering 422.
		wantUnconfirmed string
	}{
		{
			name: "top-level role with an unknown action", method: http.MethodPost,
			path: rolesPath, body: `{"key": "e", "name": "E", "permissions": ["document:nope"]}`,
		},
		{
			name: "top-level role on an unknown resource", method: http.MethodPost,
			path: rolesPath, body: `{"key": "e", "name": "E", "permissions": ["ghost:read"]}`,
		},
		{
			name: "top-level role with an action of another resource", method: http.MethodPost,
			path: rolesPath, body: `{"key": "e", "name": "E", "permissions": ["folder:read"]}`,
		},
		{
			name: "top-level role extending an unknown role", method: http.MethodPost,
			path: rolesPath, body: `{"key": "e", "name": "E", "extends": ["nobody"]}`,
		},
		{
			name: "top-level role extending a resource role", method: http.MethodPost,
			path: rolesPath, body: `{"key": "e", "name": "E", "extends": ["reader"]}`,
		},
		{
			name: "resource role with an unknown action", method: http.MethodPost,
			path: documentRoles, body: `{"key": "e", "name": "E", "permissions": ["nope"]}`,
		},
		{
			name: "resource role extending a role of another resource", method: http.MethodPost,
			path: documentRoles, body: `{"key": "e", "name": "E", "extends": ["lister"]}`,
		},
		{
			name: "resource role extending a top-level role", method: http.MethodPost,
			path: documentRoles, body: `{"key": "e", "name": "E", "extends": ["viewer"]}`,
		},
		{
			name: "permissions not a list", method: http.MethodPost, path: rolesPath,
			body: `{"key": "e", "name": "E", "permissions": "document:read"}`,
		},
		{
			name: "extends not a list of strings", method: http.MethodPost, path: rolesPath,
			body: `{"key": "e", "name": "E", "extends": [1]}`,
		},
		{
			name: "update with an unknown action", method: http.MethodPatch,
			path: rolesPath + "/viewer", body: `{"permissions": ["document:nope"]}`,
		},
		{
			name: "update extending an unknown role", method: http.MethodPatch,
			path: documentRoles + "/reader", body: `{"extends": ["nobody"]}`,
		},
		{
			name: "assign an unknown group", method: http.MethodPost,
			path: documentRoles + "/reader/permissions", body: `{"permissions": ["typo-group"]}`,
		},
		{
			name: "assign an unknown action to a top-level role", method: http.MethodPost,
			path: rolesPath + "/viewer/permissions", body: `{"permissions": ["folder:read"]}`,
		},
		{
			name: "resource role with a resource:action permission", method: http.MethodPost,
			path: documentRoles, body: `{"key": "e", "name": "E", "permissions": ["document:read"]}`,
			wantUnconfirmed: "document:read",
		},
		{
			name: "top-level role with an action without its resource", method: http.MethodPost,
			path: rolesPath, body: `{"key": "e", "name": "E", "permissions": ["read"]}`,
			wantUnconfirmed: "permission read",
		},
		{
			name: "assign a resource:action permission to a resource role", method: http.MethodPost,
			path: documentRoles + "/reader/permissions", body: `{"permissions": ["document:write"]}`,
			wantUnconfirmed: "document:write",
		},
		{
			name: "top-level role naming the resource by ID", method: http.MethodPost,
			path: rolesPath, wantUnconfirmed: ObjectID(1) + ":read",
			body: `{"key": "e", "name": "E", "permissions": ["` + ObjectID(1) + `:read"]}`,
		},
		{
			name: "resource role naming the action by ID", method: http.MethodPost,
			path: documentRoles, wantUnconfirmed: ObjectID(2),
			body: `{"key": "e", "name": "E", "permissions": ["` + ObjectID(2) + `"]}`,
		},
		{
			name: "resource role naming the action by ID with dashes", method: http.MethodPost,
			path: documentRoles, wantUnconfirmed: dashedID(ObjectID(2)),
			body: `{"key": "e", "name": "E", "permissions": ["` + dashedID(ObjectID(2)) + `"]}`,
		},
		{
			name: "extends naming the role by ID", method: http.MethodPost, path: rolesPath,
			wantUnconfirmed: ObjectID(7),
			body:            `{"key": "e", "name": "E", "extends": ["` + ObjectID(7) + `"]}`,
		},
		{
			name: "role extending itself", method: http.MethodPatch, path: rolesPath + "/viewer",
			body: `{"extends": ["viewer"]}`, wantUnconfirmed: "extend itself",
		},
		{
			name: "extends making a cycle", method: http.MethodPatch, path: rolesPath + "/viewer",
			body: `{"extends": ["editor"]}`, wantUnconfirmed: "extend itself",
		},
		{
			name: "remove a permission that names no action", method: http.MethodDelete,
			path: rolesPath + "/viewer/permissions", body: `{"permissions": ["document:nope"]}`,
			wantUnconfirmed: "document:nope",
		},
		{
			name: "remove a resource:action permission from a resource role", method: http.MethodDelete,
			path: documentRoles + "/reader/permissions",
			body: `{"permissions": ["document:read"]}`, wantUnconfirmed: "document:read",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, Resources, Roles, ResourceRoles)
			send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
				"actions": {"read": {"name": "Read"}, "write": {"name": "Write"}}}`, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath, `{"key": "folder", "name": "Folder",
				"actions": {"list": {"name": "List"}}}`, http.StatusOK)
			m.AddActionGroup("document", "editors", "read", "write")
			before := map[string]map[string]any{}
			for _, role := range []struct{ roles, key, body string }{
				{rolesPath, "viewer", `"permissions": ["document:read", "document:editors"]`},
				{rolesPath, "editor", `"extends": ["viewer"]`},
				{documentRoles, "reader", `"permissions": ["read", "editors"]`},
				{resourcesPath + "/folder/roles", "lister", `"permissions": ["list"]`},
			} {
				before[role.roles+"/"+role.key] = send(t, m, http.MethodPost, role.roles,
					`{"key": "`+role.key+`", "name": "N", `+role.body+`}`, http.StatusOK)
			}

			wantStatus := http.StatusUnprocessableEntity
			if tt.wantUnconfirmed != "" {
				wantStatus = http.StatusNotImplemented
			}
			send(t, m, tt.method, tt.path, tt.body, wantStatus)

			if tt.wantUnconfirmed != "" {
				wantUnconfirmed(t, rec, tt.wantUnconfirmed)
			} else if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none for a request the API rejects", got)
			}
			wantStoredKeys(t, m, "resource_action_groups/document:editors",
				"resource_roles/document:reader", "resource_roles/folder:lister",
				"resources/document", "resources/folder", "roles/editor", "roles/viewer")
			for path, role := range before {
				if after := send(t, m, http.MethodGet, path, "", http.StatusOK); !reflect.DeepEqual(
					after, role) {
					t.Errorf("%s after the rejected request = %v, want it unchanged: %v", path,
						after, role)
				}
			}
		})
	}
}

// TestRoleAttributes checks that a top-level role and a role of a resource store
// their attributes as given, numbers as written, that an update replaces them, that
// an update that leaves them out keeps them, and that null clears them, on create
// and on update.
func TestRoleAttributes(t *testing.T) {
	m := New(t, Resources, Roles, ResourceRoles)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}}}`, http.StatusOK)
	for _, path := range []string{rolesPath, resourcesPath + "/document/roles"} {
		t.Run(path, func(t *testing.T) {
			created := send(t, m, http.MethodPost, path, `{"key": "auditor", "name": "Auditor",
				"attributes": {"tier": "gold", "quota": 9007199254740993}}`, http.StatusOK)
			wantFields(t, created, `{"attributes": {"tier": "gold", "quota": 9007199254740993}}`)

			rolePath := path + "/auditor"
			send(t, m, http.MethodPatch, rolePath, `{"attributes": {"tier": "silver"}}`,
				http.StatusOK)
			send(t, m, http.MethodPatch, rolePath, `{"name": "Chief auditor"}`, http.StatusOK)
			wantFields(t, send(t, m, http.MethodGet, rolePath, "", http.StatusOK),
				`{"name": "Chief auditor", "attributes": {"tier": "silver"}}`)

			send(t, m, http.MethodPatch, rolePath, `{"attributes": null}`, http.StatusOK)
			wantFields(t, send(t, m, http.MethodGet, rolePath, "", http.StatusOK),
				`{"attributes": null}`)

			send(t, m, http.MethodPost, path, `{"key": "plain", "name": "Plain",
				"attributes": null}`, http.StatusOK)
			wantFields(t, send(t, m, http.MethodGet, path+"/plain", "", http.StatusOK),
				`{"attributes": null}`)
		})
	}
}
