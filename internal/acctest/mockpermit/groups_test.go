package mockpermit

import (
	"net/http"
	"testing"
)

const (
	groupsPath      = schemaPath + "/groups"
	engineeringBody = `{"group_instance_key": "engineering", "group_tenant": "acme"}`
)

// newGroupsFixture returns a mock with the group resource (ID 1) and its member
// role (2), the team resource (3), and the acme tenant (4).
func newGroupsFixture(t *testing.T, tb testing.TB) *Server {
	t.Helper()
	m := New(tb, Resources, ResourceRoles, Tenants, ResourceInstances, GroupRoles, Groups)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "group", "name": "Group",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath+"/group/roles",
		`{"key": "member", "name": "Member"}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "team", "name": "Team",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, tenantsPath, `{"key": "acme", "name": "Acme"}`, http.StatusOK)
	return m
}

// TestGroupState creates a group of the default type and groups of another type,
// one with the same key, reads them by type and key, by key alone and by ID, and
// deletes them: a key that a group of the type has is refused, a key alone names a
// group of the type group, and a group that is gone is not found.
func TestGroupState(t *testing.T) {
	m := newGroupsFixture(t, t)

	created := send(t, m, http.MethodPost, groupsPath, engineeringBody, http.StatusOK)
	send(t, m, http.MethodPost, groupsPath, `{"group_instance_key": "design",
		"group_tenant": "acme", "group_resource_type_key": "team"}`, http.StatusOK)
	send(t, m, http.MethodPost, groupsPath, `{"group_instance_key": "ops",
		"group_tenant": "acme", "group_resource_type_key": null}`, http.StatusOK)
	send(t, m, http.MethodPost, groupsPath, `{"group_instance_key": "engineering",
		"group_tenant": "acme", "group_resource_type_key": "team"}`, http.StatusOK)

	wantObject(t, created, `{"group_instance_key": "engineering",
		"group_resource_type_key": "group", "group_tenant": "acme", "assigned_roles": [],
		"users": []}`)
	engineering := `{"id": "` + ObjectID(5) + `", "group_instance_key": "engineering",
		"group_resource_type_key": "group", "group_tenant": "acme"}`
	for _, ident := range []string{"engineering", "group:engineering", ObjectID(5)} {
		wantObject(t, send(t, m, http.MethodGet, groupsPath+"/direct/"+ident, "",
			http.StatusOK), engineering)
	}
	wantFields(t, send(t, m, http.MethodGet, groupsPath+"/direct/team:engineering", "",
		http.StatusOK), `{"group_resource_type_key": "team"}`)
	wantFields(t, send(t, m, http.MethodGet, groupsPath+"/direct/team:design", "",
		http.StatusOK), `{"group_resource_type_key": "team", "group_instance_key": "design"}`)
	send(t, m, http.MethodGet, groupsPath+"/direct/design", "", http.StatusNotFound)
	wantFields(t, send(t, m, http.MethodGet, groupsPath+"/direct/ops", "", http.StatusOK),
		`{"group_resource_type_key": "group"}`)
	wantFields(t, send(t, m, http.MethodPost, groupsPath, engineeringBody,
		http.StatusConflict), `{"error_code": "DUPLICATE_ENTITY"}`)
	wantStoredKeys(t, m, "groups/group:engineering", "groups/group:ops",
		"groups/team:design", "groups/team:engineering", "resource_roles/group:member",
		"resource_roles/team:member", "resources/group", "resources/team", "tenants/acme")

	send(t, m, http.MethodDelete, groupsPath+"/design", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, groupsPath+"/engineering", "", http.StatusNoContent)
	send(t, m, http.MethodDelete, groupsPath+"/team:engineering", "", http.StatusNoContent)

	send(t, m, http.MethodGet, groupsPath+"/direct/engineering", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, groupsPath+"/group:engineering", "", http.StatusNotFound)
	wantStoredKeys(t, m, "groups/group:ops", "groups/team:design",
		"resource_roles/group:member", "resource_roles/team:member", "resources/group",
		"resources/team", "tenants/acme")
}

// TestGroupMemberRole checks that a create adds the member role of a type that has
// none, with no permissions, and that the delete of the last group of a type
// deletes the role, unless a resource instance of the type is left.
func TestGroupMemberRole(t *testing.T) {
	m := newGroupsFixture(t, t)
	teamGroup := func(key string) string {
		return `{"group_instance_key": "` + key + `", "group_tenant": "acme",
			"group_resource_type_key": "team"}`
	}

	send(t, m, http.MethodPost, groupsPath, teamGroup("design"), http.StatusOK)
	send(t, m, http.MethodPost, groupsPath, teamGroup("ops"), http.StatusOK)

	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/team/roles/member", "",
		http.StatusOK), `{"key": "member", "name": "Member", "permissions": [],
		"resource": "team"}`)
	send(t, m, http.MethodDelete, groupsPath+"/team:design", "", http.StatusNoContent)
	send(t, m, http.MethodGet, resourcesPath+"/team/roles/member", "", http.StatusOK)
	send(t, m, http.MethodPost, resourceInstancesPath, `{"key": "platform",
		"resource": "team", "tenant": "acme"}`, http.StatusOK)
	send(t, m, http.MethodDelete, groupsPath+"/team:ops", "", http.StatusNoContent)
	send(t, m, http.MethodGet, resourcesPath+"/team/roles/member", "", http.StatusOK)
	send(t, m, http.MethodPost, groupsPath, teamGroup("platform"), http.StatusConflict)
	send(t, m, http.MethodDelete, resourceInstancesPath+"/team:platform", "",
		http.StatusNoContent)
	send(t, m, http.MethodPost, groupsPath, teamGroup("ops"), http.StatusOK)
	send(t, m, http.MethodDelete, groupsPath+"/team:ops", "", http.StatusNoContent)

	send(t, m, http.MethodGet, resourcesPath+"/team/roles/member", "", http.StatusNotFound)
	wantStoredKeys(t, m, "resource_roles/group:member", "resources/group", "resources/team",
		"tenants/acme")
}

// TestGroupRequestErrors sends creates the API refuses, and checks that each gets
// its status without failing the test or storing a group.
func TestGroupRequestErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			name:       "no tenant",
			body:       `{"group_instance_key": "engineering"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name:       "no key",
			body:       `{"group_tenant": "acme"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "an unknown field",
			body: `{"group_instance_key": "engineering", "group_tenant": "acme",
				"users": []}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name:       "an unknown tenant",
			body:       `{"group_instance_key": "engineering", "group_tenant": "globex"}`,
			wantStatus: http.StatusNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newGroupsFixture(t, rec)
			want := m.StoredKeys()

			send(t, m, http.MethodPost, groupsPath, tt.body, tt.wantStatus)

			if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none", got)
			}
			wantStoredKeys(t, m, want...)
		})
	}
}

// TestGroupUnconfirmedBehaviour checks that the fake fails the test, rather than
// guess, on a create whose resource type the API would create, and on the delete
// of a group that still has a role, and changes nothing.
func TestGroupUnconfirmedBehaviour(t *testing.T) {
	tests := []struct {
		name      string
		method    string
		path      string
		body      string
		wantError string
	}{
		{
			name: "create of a type that does not exist", method: http.MethodPost,
			path: groupsPath, body: `{"group_instance_key": "design", "group_tenant": "acme",
				"group_resource_type_key": "squad"}`,
			wantError: "the group's resource type squad does not exist",
		},
		{
			name: "delete of a group with a role", method: http.MethodDelete,
			path: groupsPath + "/engineering", wantError: "the group still has roles",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newGroupsFixture(t, rec)
			send(t, m, http.MethodPost, groupsPath, engineeringBody, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath+"/group/roles",
				`{"key": "lead", "name": "Lead"}`, http.StatusOK)
			send(t, m, http.MethodPost, resourceInstancesPath, `{"key": "platform",
				"resource": "group", "tenant": "acme"}`, http.StatusOK)
			send(t, m, http.MethodPost, groupsPath+"/engineering/roles", `{"role": "lead",
				"resource": "group", "resource_instance": "platform", "tenant": "acme"}`,
				http.StatusOK)
			want := m.StoredKeys()

			send(t, m, tt.method, tt.path, tt.body, http.StatusNotImplemented)

			wantUnconfirmed(t, rec, tt.wantError)
			wantStoredKeys(t, m, want...)
		})
	}
}
