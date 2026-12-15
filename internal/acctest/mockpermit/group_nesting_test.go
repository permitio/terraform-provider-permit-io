package mockpermit

import (
	"net/http"
	"testing"
)

const (
	engineeringChildPath    = groupsPath + "/engineering/assign_group"
	engineeringChildrenPath = groupsPath + "/engineering/children"
	platformChildBody       = `{"group_instance_key": "platform"}`
)

// newNestingFixture returns the mock of newMembersFixture with the platform (7)
// and design (8) groups of acme, and the ops group (10) of the globex tenant (9).
func newNestingFixture(t *testing.T, tb testing.TB) *Server {
	t.Helper()
	m := newMembersFixture(t, tb)
	for _, key := range []string{"platform", "design"} {
		send(t, m, http.MethodPost, groupsPath, `{"group_instance_key": "`+key+`",
			"group_tenant": "acme"}`, http.StatusOK)
	}
	send(t, m, http.MethodPost, tenantsPath, `{"key": "globex", "name": "Globex"}`,
		http.StatusOK)
	send(t, m, http.MethodPost, groupsPath, `{"group_instance_key": "ops",
		"group_tenant": "globex"}`, http.StatusOK)
	return m
}

// TestGroupNestingState makes groups children of engineering by key, by type and
// key and by ID, lists them a page at a time, and removes them: a link that exists
// gets 409, as in the API.
func TestGroupNestingState(t *testing.T) {
	m := newNestingFixture(t, t)
	group := func(id int, key string) string {
		return `{"id": "` + ObjectID(id) + `", "group_instance_key": "` + key + `",
			"group_resource_type_key": "group", "group_tenant": "acme"}`
	}
	wantPage := func(query, wantBody string) {
		t.Helper()
		wantObject(t, send(t, m, http.MethodGet, engineeringChildrenPath+query, "",
			http.StatusOK), wantBody)
	}

	added := send(t, m, http.MethodPut, engineeringChildPath, `{"group_instance_key":
		"group:design"}`, http.StatusOK)
	send(t, m, http.MethodPut, groupsPath+"/"+ObjectID(6)+"/assign_group",
		`{"group_instance_key": "`+ObjectID(7)+`"}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodPut, engineeringChildPath, platformChildBody,
		http.StatusConflict), `{"error_code": "DUPLICATE_ENTITY"}`)

	wantObject(t, added, `{"group_instance_key": "engineering",
		"group_resource_type_key": "group", "group_tenant": "acme"}`)
	wantStoredKeys(t, m, "group_links/group:engineering:group:design",
		"group_links/group:engineering:group:platform", "groups/group:design",
		"groups/group:engineering", "groups/group:ops", "groups/group:platform",
		"resource_roles/group:member", "resources/group", "tenants/acme", "tenants/globex",
		"users/alice", "users/bob")
	wantPage("", `{"data": [`+group(7, "platform")+`, `+group(8, "design")+`],
		"total_count": 2, "page_count": 1}`)
	wantPage("?page=2&per_page=1", `{"data": [`+group(8, "design")+`], "total_count": 2,
		"page_count": 2}`)
	wantPage("?page=3&per_page=1", `{"data": [], "total_count": 2, "page_count": 2}`)
	wantPage("?per_page=1", `{"data": [`+group(7, "platform")+`], "total_count": 2,
		"page_count": 2}`)
	send(t, m, http.MethodGet, engineeringChildrenPath+"?per_page=101", "",
		http.StatusUnprocessableEntity)

	send(t, m, http.MethodDelete, engineeringChildPath, platformChildBody, http.StatusNoContent)

	wantPage("", `{"data": [`+group(8, "design")+`], "total_count": 1, "page_count": 1}`)
}

// TestGroupLinksGoWithTheirGroups checks that deleting a group, through the API or
// with DeleteStored, removes its links to its parents and its children.
func TestGroupLinksGoWithTheirGroups(t *testing.T) {
	m := newNestingFixture(t, t)
	send(t, m, http.MethodPut, engineeringChildPath, platformChildBody, http.StatusOK)
	send(t, m, http.MethodPut, groupsPath+"/platform/assign_group",
		`{"group_instance_key": "design"}`, http.StatusOK)
	send(t, m, http.MethodPut, groupsPath+"/design/assign_group",
		`{"group_instance_key": "engineering"}`, http.StatusOK)

	send(t, m, http.MethodDelete, groupsPath+"/platform", "", http.StatusNoContent)

	wantFields(t, send(t, m, http.MethodGet, engineeringChildrenPath, "", http.StatusOK),
		`{"data": [], "total_count": 0}`)
	wantFields(t, send(t, m, http.MethodGet, groupsPath+"/design/children", "",
		http.StatusOK), `{"total_count": 1}`)
	m.DeleteStored("groups/group:engineering")
	wantFields(t, send(t, m, http.MethodGet, groupsPath+"/design/children", "",
		http.StatusOK), `{"data": [], "total_count": 0}`)
}

// TestGroupNestingRequestErrors sends requests the API refuses, and checks that
// each gets its status without failing the test or changing what is stored.
func TestGroupNestingRequestErrors(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		wantStatus               int
	}{
		{
			name: "no child", method: http.MethodPut, path: engineeringChildPath,
			body: `{}`, wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "an unknown field", method: http.MethodPut, path: engineeringChildPath,
			body:       `{"group_instance_key": "platform", "tenant": "acme"}`,
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "a parent that does not exist", method: http.MethodPut,
			path: groupsPath + "/sales/assign_group", body: platformChildBody,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "a removal from a parent that does not exist", method: http.MethodDelete,
			path: groupsPath + "/sales/assign_group", body: platformChildBody,
			wantStatus: http.StatusNotFound,
		},
		{
			name: "a list of a group that does not exist", method: http.MethodGet,
			path: groupsPath + "/sales/children", wantStatus: http.StatusNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newNestingFixture(t, rec)
			want := m.StoredKeys()

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none", got)
			}
			wantStoredKeys(t, m, want...)
		})
	}
}

// TestGroupNestingUnconfirmedBehaviour checks that the fake fails the test, rather
// than guess, on a child that does not exist, a group linked to itself or to a
// group of another tenant, and the removal of a link that does not exist, and
// changes nothing.
func TestGroupNestingUnconfirmedBehaviour(t *testing.T) {
	tests := []struct {
		name, method, body, wantError string
	}{
		{
			name: "a child that does not exist", method: http.MethodPut,
			body:      `{"group_instance_key": "sales"}`,
			wantError: "the child group sales does not exist",
		},
		{
			name: "the group itself", method: http.MethodPut,
			body:      `{"group_instance_key": "group:engineering"}`,
			wantError: "the body names the group in the path",
		},
		{
			name: "a group of another tenant", method: http.MethodPut,
			body:      `{"group_instance_key": "ops"}`,
			wantError: "the two groups are in different tenants",
		},
		{
			name: "the removal of a link that does not exist", method: http.MethodDelete,
			body:      `{"group_instance_key": "design"}`,
			wantError: "the group is not a child of this group",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newNestingFixture(t, rec)
			send(t, m, http.MethodPut, engineeringChildPath, platformChildBody, http.StatusOK)
			want := m.StoredKeys()

			send(t, m, tt.method, engineeringChildPath, tt.body, http.StatusNotImplemented)

			wantUnconfirmed(t, rec, tt.wantError)
			wantStoredKeys(t, m, want...)
		})
	}
}
