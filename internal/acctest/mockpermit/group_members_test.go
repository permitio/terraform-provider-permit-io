package mockpermit

import (
	"net/http"
	"testing"
)

const (
	engineeringUsersPath = groupsPath + "/engineering/users"
	acmeTenantBody       = `{"tenant": "acme"}`
)

// newMembersFixture returns a mock with the group resource (ID 1), the acme tenant
// (2), the users alice (3) and bob (4), and the engineering group of acme (6) with
// its type's member role (5).
func newMembersFixture(t *testing.T, tb testing.TB) *Server {
	t.Helper()
	m := New(tb, Resources, ResourceRoles, Tenants, Users, Groups, GroupMembers, GroupNesting)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "group", "name": "Group",
		"actions": {}}`, http.StatusOK)
	send(t, m, http.MethodPost, tenantsPath, `{"key": "acme", "name": "Acme"}`, http.StatusOK)
	m.AddUser(`{"key": "alice"}`)
	m.AddUser(`{"key": "bob"}`)
	send(t, m, http.MethodPost, groupsPath, engineeringBody, http.StatusOK)
	return m
}

// TestGroupMemberState adds users to a group by key and by ID, lists them a page at
// a time, and removes them: adding a member again and removing a user who is not
// a member both succeed, as in the API.
func TestGroupMemberState(t *testing.T) {
	m := newMembersFixture(t, t)
	alice := `{"id": "` + ObjectID(3) + `", "key": "alice"}`
	bob := `{"id": "` + ObjectID(4) + `", "key": "bob"}`
	wantPage := func(query, wantBody string) {
		t.Helper()
		wantObject(t, send(t, m, http.MethodGet, engineeringUsersPath+query, "",
			http.StatusOK), wantBody)
	}

	added := send(t, m, http.MethodPut, engineeringUsersPath+"/bob", acmeTenantBody,
		http.StatusOK)
	send(t, m, http.MethodPut, groupsPath+"/group:engineering/users/"+ObjectID(3),
		acmeTenantBody, http.StatusOK)
	send(t, m, http.MethodPut, engineeringUsersPath+"/alice", `{"tenant": "ignored"}`,
		http.StatusOK)

	wantObject(t, added, `{"group_instance_key": "engineering",
		"group_resource_type_key": "group", "group_tenant": "acme"}`)
	wantStoredKeys(t, m, "group_members/group:engineering:alice",
		"group_members/group:engineering:bob", "groups/group:engineering",
		"resource_roles/group:member", "resources/group", "tenants/acme", "users/alice",
		"users/bob")
	wantPage("", `{"data": [`+alice+`, `+bob+`], "total_count": 2, "page_count": 1}`)
	wantPage("?page=2&per_page=1", `{"data": [`+bob+`], "total_count": 2, "page_count": 2}`)
	wantPage("?page=3&per_page=1", `{"data": [], "total_count": 2, "page_count": 2}`)
	send(t, m, http.MethodGet, engineeringUsersPath+"?per_page=101", "",
		http.StatusUnprocessableEntity)

	send(t, m, http.MethodDelete, engineeringUsersPath+"/alice", acmeTenantBody,
		http.StatusNoContent)
	send(t, m, http.MethodDelete, engineeringUsersPath+"/alice", acmeTenantBody,
		http.StatusNoContent)

	wantPage("", `{"data": [`+bob+`], "total_count": 1, "page_count": 1}`)
}

// TestGroupMembersGoWithTheirObjects checks that deleting a user removes the user
// from its groups, and that deleting a group, through the API or with
// DeleteStored, removes its members, as the API does.
func TestGroupMembersGoWithTheirObjects(t *testing.T) {
	m := newMembersFixture(t, t)
	send(t, m, http.MethodPost, groupsPath, `{"group_instance_key": "design",
		"group_tenant": "acme"}`, http.StatusOK)
	for _, group := range []string{"engineering", "design"} {
		for _, user := range []string{"alice", "bob"} {
			send(t, m, http.MethodPut, groupsPath+"/"+group+"/users/"+user, acmeTenantBody,
				http.StatusOK)
		}
	}

	send(t, m, http.MethodDelete, factsPath+"/users/alice", "", http.StatusNoContent)
	wantStoredKeys(t, m, "group_members/group:design:bob",
		"group_members/group:engineering:bob", "groups/group:design",
		"groups/group:engineering", "resource_roles/group:member", "resources/group",
		"tenants/acme", "users/bob")

	send(t, m, http.MethodDelete, groupsPath+"/engineering", "", http.StatusNoContent)
	m.DeleteStored("groups/group:design")

	wantStoredKeys(t, m, "resources/group", "tenants/acme", "users/bob")
}

// TestGroupMemberRequestErrors sends requests the API refuses, and checks that each
// gets its status without failing the test or changing what is stored.
func TestGroupMemberRequestErrors(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		wantStatus               int
	}{
		{
			name: "no tenant", method: http.MethodPut, path: engineeringUsersPath + "/alice",
			body: `{}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "an unknown field", method: http.MethodPut,
			path: engineeringUsersPath + "/alice", body: `{"tenant": "acme", "role": "member"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "an add to a group that does not exist", method: http.MethodPut,
			path: groupsPath + "/design/users/alice", body: acmeTenantBody,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "a removal from a group that does not exist", method: http.MethodDelete,
			path: groupsPath + "/design/users/alice", body: acmeTenantBody,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "a list of a group that does not exist", method: http.MethodGet,
			path: groupsPath + "/design/users", wantStatus: http.StatusNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newMembersFixture(t, rec)
			want := m.StoredKeys()

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none", got)
			}
			wantStoredKeys(t, m, want...)
		})
	}
}

// TestGroupMemberUnconfirmedBehaviour checks that the fake fails the test, rather
// than guess, on a request for a user that does not exist, and changes nothing.
func TestGroupMemberUnconfirmedBehaviour(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newMembersFixture(t, rec)
			want := m.StoredKeys()

			send(t, m, method, engineeringUsersPath+"/carol", acmeTenantBody,
				http.StatusNotImplemented)

			wantUnconfirmed(t, rec, "the user does not exist")
			wantStoredKeys(t, m, want...)
		})
	}
}
