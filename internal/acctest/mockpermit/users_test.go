package mockpermit

import (
	"net/http"
	"testing"
)

const usersPath = factsPath + "/users"

func TestUserState(t *testing.T) {
	m := New(t, Users)

	id := m.AddUser(`{"key": "alice", "email": "alice@example.com", "first_name": "Alice",
		"last_name": "Doe", "attributes": {"team": "docs"}}`)
	bobID := m.AddUser(`{"key": "bob"}`)

	if id != ObjectID(1) || bobID != ObjectID(2) {
		t.Errorf("AddUser() = %q and %q, want %q and %q", id, bobID, ObjectID(1), ObjectID(2))
	}
	wantAlice := `{
		"id": "` + ObjectID(1) + `", "key": "alice", "email": "alice@example.com",
		"first_name": "Alice", "last_name": "Doe", "attributes": {"team": "docs"},
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantObject(t, send(t, m, http.MethodGet, usersPath+"/alice", "", http.StatusOK), wantAlice)
	wantObject(t, send(t, m, http.MethodGet, usersPath+"/"+ObjectID(1), "", http.StatusOK),
		wantAlice)
	wantFields(t, send(t, m, http.MethodGet, usersPath+"/bob", "", http.StatusOK),
		`{"key": "bob", "attributes": {}}`)
	send(t, m, http.MethodGet, usersPath+"/carol", "", http.StatusNotFound)
	wantStoredKeys(t, m, "users/alice", "users/bob")
}

// TestUserWrites checks that a user is created, updated and deleted the way the API
// does it: a key with the characters the spec allows, a PATCH that overwrites the
// fields it has, nulls included, keeps the others and replaces the attributes whole,
// and requests that find the user by key or ID. The fake stores and answers an
// integer beyond 2^53 with the digits it was sent.
func TestUserWrites(t *testing.T) {
	m := New(t, Users)
	const key = "svc|ci@example.com+1.a_b-c"
	const path = usersPath + "/" + key

	created := send(t, m, http.MethodPost, usersPath, `{"key": "`+key+`",
		"email": "ci@example.com", "first_name": "CI",
		"attributes": {"team": "ops", "account": 9007199254740993}}`, http.StatusOK)

	wantObject(t, created, `{
		"id": "`+ObjectID(1)+`", "key": "`+key+`", "email": "ci@example.com",
		"first_name": "CI", "attributes": {"team": "ops", "account": 9007199254740993},
		"organization_id": "`+OrganizationID+`", "project_id": "`+ProjectID+`",
		"environment_id": "`+EnvironmentID+`",
		"created_at": "`+timestamp+`", "updated_at": "`+timestamp+`"
	}`)
	if err := m.CheckStoredJSON("users/"+key, "attributes",
		`{"account":9007199254740993,"team":"ops"}`)(nil); err != nil {
		t.Error(err)
	}

	updated := send(t, m, http.MethodPatch, path, `{"email": null, "last_name": "Bot",
		"attributes": {"tier": 2}}`, http.StatusOK)
	wantFields(t, updated, `{"key": "`+key+`", "email": null, "first_name": "CI",
		"last_name": "Bot", "attributes": {"tier": 2}}`)
	cleared := send(t, m, http.MethodPatch, usersPath+"/"+ObjectID(1),
		`{"first_name": null, "attributes": {}}`, http.StatusOK)
	wantFields(t, cleared, `{"first_name": null, "last_name": "Bot", "attributes": {}}`)
	wantFields(t, send(t, m, http.MethodGet, path, "", http.StatusOK),
		`{"first_name": null, "last_name": "Bot", "attributes": {}}`)

	send(t, m, http.MethodDelete, usersPath+"/"+dashedID(ObjectID(1)), "",
		http.StatusNoContent)
	send(t, m, http.MethodGet, path, "", http.StatusNotFound)
	send(t, m, http.MethodPatch, path, `{"first_name": "CI"}`, http.StatusNotFound)
	send(t, m, http.MethodDelete, path, "", http.StatusNotFound)
	wantStoredKeys(t, m)
}

// TestUserEmailStoredAsTheAPIStoresIt checks that the fake stores an email the way
// the API does on create and update: without a display name or the spaces around
// the address, with the domain in lowercase and the local part as it was sent. The
// fake leaves rejecting an email that is not an address to the API.
func TestUserEmailStoredAsTheAPIStoresIt(t *testing.T) {
	m := New(t, Users)

	created := send(t, m, http.MethodPost, usersPath,
		`{"key": "jane", "email": " Jane.Doe@Example.COM "}`, http.StatusOK)
	wantFields(t, created, `{"email": "Jane.Doe@example.com"}`)

	updated := send(t, m, http.MethodPatch, usersPath+"/jane",
		`{"email": "Jane Doe <Jane@Mail.Example.org>"}`, http.StatusOK)
	wantFields(t, updated, `{"email": "Jane@mail.example.org"}`)

	noLocalPart := send(t, m, http.MethodPatch, usersPath+"/jane", `{"email": "@Example.com"}`,
		http.StatusOK)
	wantFields(t, noLocalPart, `{"email": "@example.com"}`)

	kept := send(t, m, http.MethodPatch, usersPath+"/jane", `{"email": "Jane@example.com"}`,
		http.StatusOK)
	wantFields(t, kept, `{"email": "Jane@example.com"}`)
	wantFields(t, send(t, m, http.MethodGet, usersPath+"/jane", "", http.StatusOK),
		`{"email": "Jane@example.com"}`)
}

// TestUserDeleteRemovesRoleAssignments checks that deleting a user deletes its role
// assignments, as the API does, and keeps those of other users.
func TestUserDeleteRemovesRoleAssignments(t *testing.T) {
	m := New(t, Users, Roles, Tenants, RoleAssignments)
	send(t, m, http.MethodPost, tenantsPath, `{"key": "acme", "name": "Acme"}`, http.StatusOK)
	send(t, m, http.MethodPost, rolesPath, `{"key": "editor", "name": "Editor"}`, http.StatusOK)
	send(t, m, http.MethodPost, usersPath, `{"key": "alice"}`, http.StatusOK)
	send(t, m, http.MethodPost, usersPath, `{"key": "bob"}`, http.StatusOK)
	send(t, m, http.MethodPost, usersPath+"/alice/roles", editorInAcme, http.StatusOK)
	send(t, m, http.MethodPost, usersPath+"/bob/roles", editorInAcme, http.StatusOK)

	send(t, m, http.MethodDelete, usersPath+"/alice", "", http.StatusNoContent)

	wantStoredKeys(t, m, "role_assignments/bob:editor:acme:", "roles/editor", "tenants/acme",
		"users/bob")
}

// TestUserRejectedRequests checks that the fake answers a request the API rejects
// with the API's status and changes nothing, and that it fails the test on a
// request whose effect on the API is unconfirmed.
func TestUserRejectedRequests(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		wantStatus               int
		wantUnconfirmed          string
	}{
		{name: "create without a key", method: http.MethodPost, path: usersPath,
			body: `{"email": "a@example.com"}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a key the spec does not allow", method: http.MethodPost,
			path: usersPath, body: `{"key": "bob smith"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a key that is not a string", method: http.MethodPost,
			path: usersPath, body: `{"key": 1}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an unknown field", method: http.MethodPost, path: usersPath,
			body: `{"key": "bob", "name": "Bob"}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an email that is not a string", method: http.MethodPost,
			path: usersPath, body: `{"key": "bob", "email": 1}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with attributes that are not an object", method: http.MethodPost,
			path: usersPath, body: `{"key": "bob", "attributes": [1]}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with the key of a user", method: http.MethodPost, path: usersPath,
			body: `{"key": "alice"}`, wantStatus: http.StatusConflict},
		{name: "create with role assignments", method: http.MethodPost, path: usersPath,
			body:       `{"key": "bob", "role_assignments": []}`,
			wantStatus: http.StatusNotImplemented, wantUnconfirmed: "role_assignments"},
		{name: "create with null attributes", method: http.MethodPost, path: usersPath,
			body: `{"key": "bob", "attributes": null}`, wantStatus: http.StatusNotImplemented,
			wantUnconfirmed: "attributes to null"},
		{name: "update with an unknown field", method: http.MethodPatch,
			path: usersPath + "/alice", body: `{"key": "bob"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "update with a last name that is not a string", method: http.MethodPatch,
			path: usersPath + "/alice", body: `{"last_name": ["Doe"]}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "update with null attributes", method: http.MethodPatch,
			path: usersPath + "/alice", body: `{"attributes": null}`,
			wantStatus: http.StatusNotImplemented, wantUnconfirmed: "attributes to null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, Users)
			m.AddUser(`{"key": "alice", "first_name": "Alice", "attributes": {"team": "docs"}}`)

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			if tt.wantUnconfirmed != "" {
				wantUnconfirmed(t, rec, tt.wantUnconfirmed)
			} else if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none for a request the API rejects", got)
			}
			wantStoredKeys(t, m, "users/alice")
			wantFields(t, send(t, m, http.MethodGet, usersPath+"/alice", "", http.StatusOK),
				`{"id": "`+ObjectID(1)+`", "first_name": "Alice", "attributes": {"team": "docs"}}`)
		})
	}
}
