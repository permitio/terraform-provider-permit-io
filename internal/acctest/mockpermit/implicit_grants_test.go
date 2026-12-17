package mockpermit

import (
	"fmt"
	"net/http"
	"testing"
)

// newFilesAndFolders returns a mock that serves sets besides the routes it uses,
// with the file and folder resources, an editor role on files, a manager role on
// folders, and the parent relation that links a file to its folder, created in
// that order.
func newFilesAndFolders(t *testing.T, sets ...Routes) *Server {
	t.Helper()
	m := New(t, append([]Routes{Resources, ResourceRoles, ResourceRelations, ImplicitGrants},
		sets...)...)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "file", "name": "File",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "folder", "name": "Folder",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath+"/file/roles", `{"key": "editor", "name": "E"}`,
		http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath+"/folder/roles", `{"key": "manager", "name": "M"}`,
		http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath+"/file/relations",
		`{"key": "parent", "name": "Parent", "subject_resource": "folder"}`, http.StatusOK)
	return m
}

func TestImplicitGrantState(t *testing.T) {
	m := newFilesAndFolders(t)
	editor := resourcesPath + "/file/roles/editor"
	viewer := resourcesPath + "/file/roles/viewer"
	send(t, m, http.MethodPost, resourcesPath+"/file/roles", `{"key": "viewer", "name": "V"}`,
		http.StatusOK)
	const grant = `{"role": "manager", "on_resource": "folder", "linked_by_relation": "parent"}`
	const neverGranted = `{"granted_to": null}`

	created := send(t, m, http.MethodPost, editor+"/implicit_grants", grant, http.StatusOK)

	wantRule := `{
		"role_id": "` + ObjectID(4) + `", "resource_id": "` + ObjectID(2) + `",
		"relation_id": "` + ObjectID(5) + `",
		"role": "manager", "on_resource": "folder", "linked_by_relation": "parent",
		"when": {"no_direct_roles_on_object": false}
	}`
	wantFields(t, created, wantRule)
	grantedTo := send(t, m, http.MethodGet, editor, "", http.StatusOK)["granted_to"]
	granted, _ := grantedTo.(map[string]any)
	rules, _ := granted["users_with_role"].([]any)
	if len(rules) != 1 {
		t.Fatalf("granted_to = %v, want one rule", grantedTo)
	}
	rule, _ := rules[0].(map[string]any)
	wantFields(t, rule, wantRule)
	wantFields(t, send(t, m, http.MethodGet, viewer, "", http.StatusOK), neverGranted)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/folder/roles/manager", "",
		http.StatusOK), neverGranted)
	send(t, m, http.MethodPost, editor+"/implicit_grants", grant, http.StatusConflict)
	wantStoredKeys(t, m, "implicit_grants/file:editor:folder:manager:parent",
		"relations/file:parent", "resource_roles/file:editor", "resource_roles/file:viewer",
		"resource_roles/folder:manager", "resources/file", "resources/folder")

	send(t, m, http.MethodDelete, editor+"/implicit_grants", grant, http.StatusNoContent)

	// The role keeps the conditions of its derivations after the last one is gone.
	wantFields(t, send(t, m, http.MethodGet, editor, "", http.StatusOK),
		`{"granted_to": {"id": "`+ObjectID(3)+`", "users_with_role": [],
			"when": {"no_direct_roles_on_object": false}}}`)
	send(t, m, http.MethodDelete, editor+"/implicit_grants", grant, http.StatusNotFound)
	wantStoredKeys(t, m, "relations/file:parent", "resource_roles/file:editor",
		"resource_roles/file:viewer", "resource_roles/folder:manager", "resources/file",
		"resources/folder")
}

// TestImplicitGrantIgnoresWhen pins that the API ignores the when of a rule: a
// grant created with no_direct_roles_on_object true reads back with the default
// false, both in the create reply and in the role's granted_to. Rule-level
// conditions are set through the implicit_grants/conditions route instead.
func TestImplicitGrantIgnoresWhen(t *testing.T) {
	m := newFilesAndFolders(t)
	editor := resourcesPath + "/file/roles/editor"
	grant := `{"role": "manager", "on_resource": "folder", "linked_by_relation": "parent",
		"when": {"no_direct_roles_on_object": true}}`
	wantWhen := `{"when": {"no_direct_roles_on_object": false}}`

	created := send(t, m, http.MethodPost, editor+"/implicit_grants", grant, http.StatusOK)

	wantFields(t, created, wantWhen)
	grantedTo := send(t, m, http.MethodGet, editor, "", http.StatusOK)["granted_to"]
	granted, _ := grantedTo.(map[string]any)
	rules, _ := granted["users_with_role"].([]any)
	if len(rules) != 1 {
		t.Fatalf("granted_to = %v, want one rule", grantedTo)
	}
	rule, _ := rules[0].(map[string]any)
	wantFields(t, rule, wantWhen)
}

func TestImplicitGrantErrors(t *testing.T) {
	tests := []struct {
		name                           string
		toRole, role, onResource, link string
		wantStatus                     int
	}{
		{
			name: "no role", toRole: "file/roles/editor", onResource: "folder", link: "parent",
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "unknown resource", toRole: "disk/roles/editor",
			role: "manager", onResource: "folder", link: "parent",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "unknown role to grant", toRole: "file/roles/owner",
			role: "manager", onResource: "folder", link: "parent",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "unknown on_resource", toRole: "file/roles/editor",
			role: "manager", onResource: "disk", link: "parent",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "role not on on_resource", toRole: "file/roles/editor",
			role: "editor", onResource: "folder", link: "parent",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "unknown relation", toRole: "file/roles/editor",
			role: "manager", onResource: "folder", link: "owner",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "relation from another resource", toRole: "file/roles/editor",
			role: "editor", onResource: "file", link: "parent",
			wantStatus: http.StatusNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newFilesAndFolders(t)
			body := fmt.Sprintf(`{"role": %q, "on_resource": %q, "linked_by_relation": %q}`,
				tt.role, tt.onResource, tt.link)

			send(t, m, http.MethodPost, resourcesPath+"/"+tt.toRole+"/implicit_grants", body,
				tt.wantStatus)

			wantStoredKeys(t, m, "relations/file:parent", "resource_roles/file:editor",
				"resource_roles/folder:manager", "resources/file", "resources/folder")
		})
	}
}

func TestImplicitGrantBodyErrors(t *testing.T) {
	const fields = `"role": "manager", "on_resource": "folder", "linked_by_relation": "parent"`
	tests := []struct {
		name, body string
	}{
		{name: "unknown field", body: `{` + fields + `, "role_id": "x"}`},
		{name: "when not an object", body: `{` + fields + `, "when": true}`},
		{
			name: "unknown field in when",
			body: `{` + fields + `, "when": {"no_direct_roles_on_object": false, "extra": 1}}`,
		},
	}
	for _, tt := range tests {
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			t.Run(tt.name+" "+method, func(t *testing.T) {
				m := newFilesAndFolders(t)

				send(t, m, method, resourcesPath+"/file/roles/editor/implicit_grants", tt.body,
					http.StatusUnprocessableEntity)

				wantStoredKeys(t, m, "relations/file:parent", "resource_roles/file:editor",
					"resource_roles/folder:manager", "resources/file", "resources/folder")
			})
		}
	}
}
