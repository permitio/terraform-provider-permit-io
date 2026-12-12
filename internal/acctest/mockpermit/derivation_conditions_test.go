package mockpermit

import (
	"net/http"
	"testing"
)

// newDerivedEditor returns newFilesAndFolders with the derivation that makes
// folder managers editors of the files in their folders.
func newDerivedEditor(t *testing.T) *Server {
	t.Helper()
	m := newFilesAndFolders(t, RoleDerivationConditions)
	send(t, m, http.MethodPost, resourcesPath+"/file/roles/editor/implicit_grants",
		`{"role": "manager", "on_resource": "folder", "linked_by_relation": "parent"}`,
		http.StatusOK)
	return m
}

// grantedTo returns the granted_to of the resource role at rolePath.
func grantedTo(t *testing.T, m *Server, rolePath string) map[string]any {
	t.Helper()
	role := send(t, m, http.MethodGet, rolePath, "", http.StatusOK)
	block, _ := role["granted_to"].(map[string]any)
	return block
}

func TestDerivationConditionsState(t *testing.T) {
	m := newDerivedEditor(t)
	editor := resourcesPath + "/file/roles/editor"
	conditions := editor + "/implicit_grants/conditions"
	wantWhen := func(noDirectRoles string) {
		t.Helper()
		wantFields(t, grantedTo(t, m, editor),
			`{"when": {"no_direct_roles_on_object": `+noDirectRoles+`}}`)
	}

	set := send(t, m, http.MethodPut, conditions, `{"no_direct_roles_on_object": true}`,
		http.StatusOK)

	wantFields(t, set, `{"no_direct_roles_on_object": true}`)
	wantWhen("true")

	// The conditions stay when the role's last derivation is deleted.
	send(t, m, http.MethodDelete, editor+"/implicit_grants",
		`{"role": "manager", "on_resource": "folder", "linked_by_relation": "parent"}`,
		http.StatusNoContent)
	wantWhen("true")

	// A body without the field sets the API's default, false.
	wantFields(t, send(t, m, http.MethodPut, conditions, `{}`, http.StatusOK),
		`{"no_direct_roles_on_object": false}`)
	wantWhen("false")

	// The role is found by ID too, as the API takes either in a path.
	byID := resourcesPath + "/" + ObjectID(1) + "/roles/" + ObjectID(3) +
		"/implicit_grants/conditions"
	send(t, m, http.MethodPut, byID, `{"no_direct_roles_on_object": true}`, http.StatusOK)
	wantWhen("true")
}

func TestDerivationConditionsErrors(t *testing.T) {
	tests := []struct {
		name, path, body string
		wantStatus       int
	}{
		{
			name: "role no derivation granted", path: "/folder/roles/manager",
			body:       `{"no_direct_roles_on_object": true}`,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "unknown role", path: "/file/roles/owner",
			body: `{"no_direct_roles_on_object": true}`, wantStatus: http.StatusNotFound,
		},
		{
			name: "unknown resource", path: "/disk/roles/editor",
			body: `{"no_direct_roles_on_object": true}`, wantStatus: http.StatusNotFound,
		},
		{
			name: "unknown field", path: "/file/roles/editor",
			body:       `{"no_direct_roles_on_object": true, "extra": 1}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "not a boolean", path: "/file/roles/editor",
			body:       `{"no_direct_roles_on_object": "yes"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newDerivedEditor(t)

			send(t, m, http.MethodPut, resourcesPath+tt.path+"/implicit_grants/conditions",
				tt.body, tt.wantStatus)

			wantFields(t, grantedTo(t, m, resourcesPath+"/file/roles/editor"),
				`{"when": {"no_direct_roles_on_object": false}}`)
		})
	}
}

// TestDeletingARoleDeletesItsDerivations checks that a resource role deleted
// through the API or with DeleteStored takes the derivations that grant it and
// those from it along, so that a role created again with the same key has no
// derivation and no conditions.
func TestDeletingARoleDeletesItsDerivations(t *testing.T) {
	deletions := map[string]func(m *Server, resourceKey, roleKey string){
		"API": func(m *Server, resourceKey, roleKey string) {
			send(t, m, http.MethodDelete, resourcesPath+"/"+resourceKey+"/roles/"+roleKey, "",
				http.StatusNoContent)
		},
		"DeleteStored": func(m *Server, resourceKey, roleKey string) {
			m.DeleteStored("resource_roles/" + resourceKey + ":" + roleKey)
		},
	}
	for name, deleteRole := range deletions {
		for _, deleted := range []struct{ resource, role string }{
			{"file", "editor"}, {"folder", "manager"},
		} {
			t.Run(name+" "+deleted.resource, func(t *testing.T) {
				m := newDerivedEditor(t)

				deleteRole(m, deleted.resource, deleted.role)

				kept := map[string]string{
					"file": "resource_roles/folder:manager", "folder": "resource_roles/file:editor",
				}[deleted.resource]
				wantStoredKeys(t, m, "relations/file:parent", kept, "resources/file",
					"resources/folder")
				rolesPath := resourcesPath + "/" + deleted.resource + "/roles"
				send(t, m, http.MethodPost, rolesPath, `{"key": "`+deleted.role+`", "name": "N"}`,
					http.StatusOK)
				wantFields(t, send(t, m, http.MethodGet, rolesPath+"/"+deleted.role, "",
					http.StatusOK), `{"granted_to": null}`)
			})
		}
	}
}
