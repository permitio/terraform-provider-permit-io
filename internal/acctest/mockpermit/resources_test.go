package mockpermit

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	schemaPath         = "/v2/schema/" + ProjectID + "/" + EnvironmentID
	resourcesPath      = schemaPath + "/resources"
	userAttributesPath = resourcesPath + "/__user/attributes"
)

// send makes a request to the mock, fails the test unless the status is
// wantStatus, and returns the decoded JSON response body, or nil when there is
// none.
func send(t *testing.T, m *Server, method, path, body string, wantStatus int) map[string]any {
	t.Helper()
	status, got := call(t, m, method, path, bearer, body)
	if status != wantStatus {
		t.Fatalf("%s %s: status %d, want %d; body %s", method, path, status, wantStatus, got)
	}
	if status == http.StatusNoContent {
		return nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("%s %s: body %q is not a JSON object: %v", method, path, got, err)
	}
	return decoded
}

// wantFields fails the test unless each top-level field of the JSON object want
// has the same value in got. Fields want leaves out are not checked.
func wantFields(t *testing.T, got map[string]any, want string) {
	t.Helper()
	var wantObject map[string]any
	if err := json.Unmarshal([]byte(want), &wantObject); err != nil {
		t.Fatalf("want %q is not a JSON object: %v", want, err)
	}
	for field, wantValue := range wantObject {
		if gotValue, ok := got[field]; !ok || !reflect.DeepEqual(gotValue, wantValue) {
			gotJSON, _ := json.Marshal(gotValue)
			wantJSON, _ := json.Marshal(wantValue)
			t.Errorf("%s = %s, want %s", field, gotJSON, wantJSON)
		}
	}
}

func wantStoredKeys(t *testing.T, m *Server, want ...string) {
	t.Helper()
	if got := m.StoredKeys(); !slices.Equal(got, want) {
		t.Errorf("StoredKeys() = %q, want %q", got, want)
	}
}

func TestResourceState(t *testing.T) {
	m := New(t, Resources)

	created := send(t, m, http.MethodPost, resourcesPath, `{
		"key": "document", "name": "Document", "urn": "prn:document",
		"actions": {
			"write": {"name": "Write", "description": "Change it"},
			"read": {"name": "Read"}
		},
		"attributes": {"pages": {"type": "number"}, "owner": {"type": "string", "description": "o"}}
	}`, http.StatusOK)

	wantResource := `{
		"id": "` + ObjectID(1) + `", "key": "document", "name": "Document", "urn": "prn:document",
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `",
		"actions": {
			"read": {"id": "` + ObjectID(2) + `", "key": "read", "name": "Read"},
			"write": {"id": "` + ObjectID(3) + `", "key": "write", "name": "Write",
				"description": "Change it"}
		},
		"attributes": {
			"owner": {"id": "` + ObjectID(4) + `", "key": "owner", "type": "string",
				"description": "o"},
			"pages": {"id": "` + ObjectID(5) + `", "key": "pages", "type": "number"}
		},
		"action_groups": {}
	}`
	wantFields(t, created, wantResource)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		wantResource)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/"+ObjectID(1), "", http.StatusOK),
		wantResource)
	wantStoredKeys(t, m, "resource_attributes/document:owner", "resource_attributes/document:pages",
		"resources/document")

	send(t, m, http.MethodPost, resourcesPath,
		`{"key": "document", "name": "Again", "actions": {}}`, http.StatusConflict)
	send(t, m, http.MethodGet, resourcesPath+"/missing", "", http.StatusNotFound)

	updated := send(t, m, http.MethodPatch, resourcesPath+"/document", `{
		"name": "Shared",
		"actions": {
			"read": {"name": "View"},
			"write": {"name": "Write", "description": "Change the text"},
			"delete": {"name": "Delete"}
		},
		"attributes": {
			"owner": {"type": "json", "description": "o"},
			"pages": {"type": "number", "description": "p"},
			"labels": {"type": "array"}
		}
	}`, http.StatusOK)

	wantUpdated := `{
		"id": "` + ObjectID(1) + `", "key": "document", "name": "Shared", "urn": "prn:document",
		"actions": {
			"delete": {"id": "` + ObjectID(6) + `", "key": "delete", "name": "Delete"},
			"read": {"id": "` + ObjectID(2) + `", "key": "read", "name": "View"},
			"write": {"id": "` + ObjectID(3) + `", "key": "write", "name": "Write",
				"description": "Change the text"}
		},
		"attributes": {
			"labels": {"id": "` + ObjectID(7) + `", "key": "labels", "type": "array"},
			"owner": {"id": "` + ObjectID(4) + `", "key": "owner", "type": "json",
				"description": "o"},
			"pages": {"id": "` + ObjectID(5) + `", "key": "pages", "type": "number",
				"description": "p"}
		}
	}`
	wantFields(t, updated, wantUpdated)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		wantUpdated)

	updated = send(t, m, http.MethodPatch, resourcesPath+"/"+ObjectID(1), `{"description": "d"}`,
		http.StatusOK)
	wantFields(t, updated, `{"name": "Shared", "description": "d"}`)
	wantFields(t, updated, wantUpdated)

	send(t, m, http.MethodDelete, resourcesPath+"/document", "", http.StatusNoContent)

	wantStoredKeys(t, m)
	send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusNotFound)
	send(t, m, http.MethodPatch, resourcesPath+"/document", `{"name": "x"}`, http.StatusNotFound)
	send(t, m, http.MethodDelete, resourcesPath+"/document", "", http.StatusNotFound)
}

// TestResourcePatchNullBlockDescriptionClearsIt checks that a resource PATCH that
// sends the description of an action or an attribute as null clears it, as the API
// does.
func TestResourcePatchNullBlockDescriptionClearsIt(t *testing.T) {
	m := New(t, Resources)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read", "description": "r"}},
		"attributes": {"pages": {"type": "number", "description": "p"}}}`, http.StatusOK)

	updated := send(t, m, http.MethodPatch, resourcesPath+"/document", `{"name": "Document",
		"actions": {"read": {"name": "Read", "description": null}},
		"attributes": {"pages": {"type": "number", "description": null}}}`, http.StatusOK)

	want := `{
		"actions": {"read": {"id": "` + ObjectID(2) + `", "key": "read", "name": "Read",
			"description": null}},
		"attributes": {"pages": {"id": "` + ObjectID(3) + `", "key": "pages", "type": "number",
			"description": null}}
	}`
	wantFields(t, updated, want)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK), want)
}

// TestResourceActionAttributes checks that the attributes of an action are stored
// as given, numbers as written, that a PATCH replaces them, that null clears them,
// and that a later PATCH may leave out the null attributes and description, which
// stay null.
func TestResourceActionAttributes(t *testing.T) {
	m := New(t, Resources)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read", "description": "r",
			"attributes": {"risk": "low", "limit": 9007199254740993}}}}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		`{"actions": {"read": {"id": "`+ObjectID(2)+`", "key": "read", "name": "Read",
			"description": "r", "attributes": {"risk": "low", "limit": 9007199254740993}}}}`)

	send(t, m, http.MethodPatch, resourcesPath+"/document", `{"actions": {"read": {
		"name": "Read", "description": "r", "attributes": {"risk": "high"}}}}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		`{"actions": {"read": {"id": "`+ObjectID(2)+`", "key": "read", "name": "Read",
			"description": "r", "attributes": {"risk": "high"}}}}`)

	send(t, m, http.MethodPatch, resourcesPath+"/document", `{"actions": {"read": {
		"name": "Read", "description": null, "attributes": null}}}`, http.StatusOK)
	send(t, m, http.MethodPatch, resourcesPath+"/document",
		`{"actions": {"read": {"name": "Reading"}}}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		`{"actions": {"read": {"id": "`+ObjectID(2)+`", "key": "read", "name": "Reading"}}}`)
}

// TestResourceTypeAttributes checks that the type attributes of a resource are
// stored as given, numbers as written, that a PATCH which leaves them out keeps
// them, that one which sends them replaces them, and that null clears them.
func TestResourceTypeAttributes(t *testing.T) {
	m := New(t, Resources)
	wantTypeAttributes := func(want string) {
		t.Helper()
		wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "",
			http.StatusOK), `{"type_attributes": `+want+`}`)
	}
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {}, "type_attributes": {"tier": "gold", "quota": 9007199254740993}}`,
		http.StatusOK)
	wantTypeAttributes(`{"tier": "gold", "quota": 9007199254740993}`)

	send(t, m, http.MethodPatch, resourcesPath+"/document", `{"name": "Documents"}`,
		http.StatusOK)
	wantTypeAttributes(`{"tier": "gold", "quota": 9007199254740993}`)

	send(t, m, http.MethodPatch, resourcesPath+"/document",
		`{"type_attributes": {"owner": {"team": "docs"}}}`, http.StatusOK)
	wantTypeAttributes(`{"owner": {"team": "docs"}}`)

	send(t, m, http.MethodPatch, resourcesPath+"/document", `{"type_attributes": null}`,
		http.StatusOK)
	wantTypeAttributes(`null`)
}

func TestResourceDeleteKeepsOtherResourcesAttributes(t *testing.T) {
	m := New(t, Resources, ResourceAttributes)
	for _, key := range []string{"document", "folder"} {
		send(t, m, http.MethodPost, resourcesPath, `{"key": "`+key+`", "name": "N",
			"actions": {}, "attributes": {"owner": {"type": "string"}}}`, http.StatusOK)
	}
	send(t, m, http.MethodPost, userAttributesPath, `{"key": "owner", "type": "string"}`,
		http.StatusOK)

	send(t, m, http.MethodDelete, resourcesPath+"/document", "", http.StatusNoContent)

	wantStoredKeys(t, m, "resource_attributes/__user:owner", "resource_attributes/folder:owner",
		"resources/folder")
}

func TestResourceRequestErrors(t *testing.T) {
	tests := []struct {
		name   string
		method string
		body   string
	}{
		{name: "create without key", method: http.MethodPost, body: `{"name": "D", "actions": {}}`},
		{
			name: "create with a space in the key", method: http.MethodPost,
			body: `{"key": "a b", "name": "D", "actions": {}}`,
		},
		{
			name: "create with a colon in the key", method: http.MethodPost,
			body: `{"key": "a:b", "name": "D", "actions": {}}`,
		},
		{
			name: "create without actions", method: http.MethodPost,
			body: `{"key": "d", "name": "D"}`,
		},
		{
			name: "create with actions not an object", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": []}`,
		},
		{
			name: "create with an attribute not an object", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {}, "attributes": {"a": "string"}}`,
		},
		{
			name: "create with action attributes not an object", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {"read": {"name": "R", "attributes": []}}}`,
		},
		{
			name: "update with action attributes not an object", method: http.MethodPatch,
			body: `{"actions": {"read": {"name": "Read", "attributes": "high"}}}`,
		},
		{
			name: "update with an action not an object", method: http.MethodPatch,
			body: `{"actions": {"read": "Read"}}`,
		},
		{name: "create without name", method: http.MethodPost, body: `{"key": "d", "actions": {}}`},
		{
			name: "create with an unknown field", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {}, "tier": "gold"}`,
		},
		{
			name: "create with an unknown action field", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {"read": {"name": "R", "bogus": 1}}}`,
		},
		{
			name: "create with an unknown attribute field", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {},
				"attributes": {"a": {"type": "string", "default": "x"}}}`,
		},
		{
			name: "create with an attribute of an unknown type", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {},
				"attributes": {"pages": {"type": "integer"}}}`,
		},
		{
			name: "create with an attribute without a type", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {},
				"attributes": {"pages": {"description": "p"}}}`,
		},
		{
			name: "create with type_attributes not an object", method: http.MethodPost,
			body: `{"key": "d", "name": "D", "actions": {}, "type_attributes": []}`,
		},
		{name: "update with a key", method: http.MethodPatch, body: `{"key": "renamed"}`},
		{name: "update with an unknown field", method: http.MethodPatch, body: `{"tier": "gold"}`},
		{
			name: "update with an attribute of an unknown type", method: http.MethodPatch,
			body: `{"attributes": {"pages": {"type": "integer"}}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, Resources)
			send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
				"actions": {"read": {"name": "Read"}}}`, http.StatusOK)

			path := resourcesPath
			if tt.method == http.MethodPatch {
				path += "/document"
			}
			send(t, m, tt.method, path, tt.body, http.StatusUnprocessableEntity)

			wantStoredKeys(t, m, "resources/document")
			wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
				`{"actions": {"read": {"id": "`+ObjectID(2)+`", "key": "read", "name": "Read"}}}`)
		})
	}
}

// TestResourcePatchUnconfirmedBehaviour checks that the fake fails the test,
// rather than guess, on a resource PATCH whose effect on the API is unconfirmed.
func TestResourcePatchUnconfirmedBehaviour(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantError string
	}{
		{
			name:      "action left out",
			body:      `{"actions": {"read": {"name": "Read", "attributes": {"risk": "low"}}}}`,
			wantError: `["actions.write"]`,
		},
		{
			name: "every action left out", body: `{"actions": {}}`,
			wantError: `["actions.read" "actions.write"]`,
		},
		{
			name: "action description left out",
			body: `{"actions": {"read": {"name": "Read", "attributes": {"risk": "low"}},
				"write": {"name": "Write"}}}`,
			wantError: `["actions.write.description"]`,
		},
		{
			name: "action attributes left out",
			body: `{"actions": {"read": {"name": "Read"},
				"write": {"name": "Write", "description": "w"}}}`,
			wantError: `["actions.read.attributes"]`,
		},
		{
			name:      "attribute left out",
			body:      `{"attributes": {"pages": {"type": "number"}}}`,
			wantError: `["attributes.owner"]`,
		},
		{
			name:      "attribute description left out",
			body:      `{"attributes": {"owner": {"type": "string"}}}`,
			wantError: `["attributes.owner.description"]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, Resources)
			const resource = `{"key": "document", "name": "Document",
				"actions": {
					"read": {"name": "Read", "attributes": {"risk": "low"}},
					"write": {"name": "Write", "description": "w"}
				},
				"attributes": {"owner": {"type": "string", "description": "o"}}}`
			before := send(t, m, http.MethodPost, resourcesPath, resource, http.StatusOK)

			send(t, m, http.MethodPatch, resourcesPath+"/document", tt.body,
				http.StatusNotImplemented)

			got := rec.take()
			if len(got) != 1 || !strings.Contains(got[0], tt.wantError) ||
				!strings.Contains(got[0], "unconfirmed") {
				t.Errorf("test errors = %q, want one naming %s as unconfirmed", got, tt.wantError)
			}
			after := send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK)
			if !reflect.DeepEqual(after, before) {
				t.Errorf("resource after the refused PATCH = %v, want it unchanged: %v",
					after, before)
			}
		})
	}
}

// TestResourcePatchNestedMaps checks what a resource PATCH does with a nested map,
// as the API does: attributes left out or null stay, {} deletes every attribute,
// and a null actions is a 422, also on a resource without actions.
func TestResourcePatchNestedMaps(t *testing.T) {
	m := New(t, Resources)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {}, "attributes": {"owner": {"type": "string"}}}`, http.StatusOK)
	withOwner := `{"attributes": {"owner": {"id": "` + ObjectID(2) + `", "key": "owner",
		"type": "string"}}}`

	for _, body := range []string{`{"name": "Shared"}`, `{"attributes": null}`} {
		wantFields(t, send(t, m, http.MethodPatch, resourcesPath+"/document", body,
			http.StatusOK), withOwner)
	}
	send(t, m, http.MethodPatch, resourcesPath+"/document", `{"actions": null}`,
		http.StatusUnprocessableEntity)
	wantStoredKeys(t, m, "resource_attributes/document:owner", "resources/document")

	cleared := send(t, m, http.MethodPatch, resourcesPath+"/document", `{"attributes": {}}`,
		http.StatusOK)

	want := `{"id": "` + ObjectID(1) + `", "key": "document", "name": "Shared", "actions": {},
		"attributes": {}}`
	wantFields(t, cleared, want)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK), want)
	wantStoredKeys(t, m, "resources/document")
}

func TestUserAttributeState(t *testing.T) {
	m := New(t, ResourceAttributes)

	created := send(t, m, http.MethodPost, userAttributesPath,
		`{"key": "department", "type": "string", "description": "d"}`, http.StatusOK)

	wantAttribute := `{
		"id": "` + ObjectID(1) + `", "key": "department", "type": "string", "description": "d",
		"resource_id": "` + UserResourceID + `", "resource_key": "__user", "built_in": false,
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantAttribute)
	wantFields(t, send(t, m, http.MethodGet, userAttributesPath+"/department", "", http.StatusOK),
		wantAttribute)
	byID := resourcesPath + "/" + UserResourceID + "/attributes/" + ObjectID(1)
	wantFields(t, send(t, m, http.MethodGet, byID, "", http.StatusOK), wantAttribute)
	byDashedID := resourcesPath + "/" + dashedID(UserResourceID) + "/attributes/" +
		dashedID(ObjectID(1))
	wantFields(t, send(t, m, http.MethodGet, byDashedID, "", http.StatusOK), wantAttribute)
	send(t, m, http.MethodPost, userAttributesPath, `{"key": "department", "type": "bool"}`,
		http.StatusConflict)
	send(t, m, http.MethodPost, userAttributesPath, `{"key": "team"}`,
		http.StatusUnprocessableEntity)
	send(t, m, http.MethodPost, resourcesPath+"/missing/attributes",
		`{"key": "team", "type": "string"}`, http.StatusNotFound)
	wantStoredKeys(t, m, "resource_attributes/__user:department")

	updated := send(t, m, http.MethodPatch, userAttributesPath+"/"+ObjectID(1),
		`{"type": "array", "description": "ds"}`, http.StatusOK)

	wantFields(t, updated, `{"key": "department", "type": "array", "description": "ds"}`)
	wantFields(t, send(t, m, http.MethodGet, userAttributesPath+"/department", "", http.StatusOK),
		`{"id": "`+ObjectID(1)+`", "type": "array", "description": "ds"}`)

	send(t, m, http.MethodDelete, userAttributesPath+"/department", "", http.StatusNoContent)

	wantStoredKeys(t, m)
	send(t, m, http.MethodGet, userAttributesPath+"/department", "", http.StatusNotFound)
	send(t, m, http.MethodPatch, userAttributesPath+"/department", `{"type": "bool"}`,
		http.StatusNotFound)
	send(t, m, http.MethodDelete, userAttributesPath+"/department", "", http.StatusNotFound)
}

func TestUserAttributeRequestErrors(t *testing.T) {
	tests := []struct {
		name   string
		method string
		body   string
	}{
		{
			name: "create with an unknown field", method: http.MethodPost,
			body: `{"key": "team", "type": "string", "default": "x"}`,
		},
		{
			name: "create with an unknown type", method: http.MethodPost,
			body: `{"key": "team", "type": "integer"}`,
		},
		{
			name: "create with a dot in the key", method: http.MethodPost,
			body: `{"key": "team.name", "type": "string"}`,
		},
		{name: "update with a key", method: http.MethodPatch, body: `{"key": "dept"}`},
		{name: "update with an unknown field", method: http.MethodPatch, body: `{"default": "x"}`},
		{name: "update with an unknown type", method: http.MethodPatch, body: `{"type": "integer"}`},
		{name: "update with a null type", method: http.MethodPatch, body: `{"type": null}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, ResourceAttributes)
			before := send(t, m, http.MethodPost, userAttributesPath,
				`{"key": "department", "type": "string"}`, http.StatusOK)
			path := userAttributesPath
			if tt.method == http.MethodPatch {
				path += "/department"
			}

			send(t, m, tt.method, path, tt.body, http.StatusUnprocessableEntity)

			wantStoredKeys(t, m, "resource_attributes/__user:department")
			after := send(t, m, http.MethodGet, userAttributesPath+"/department", "",
				http.StatusOK)
			if !reflect.DeepEqual(after, before) {
				t.Errorf("attribute after the rejected request = %v, want it unchanged: %v",
					after, before)
			}
		})
	}
}

// TestUnmodelledBodyFields checks that the fake fails the test, rather than guess,
// on a body that sets a field of the API's request model that it does not model.
func TestUnmodelledBodyFields(t *testing.T) {
	documentRoles := resourcesPath + "/document/roles"
	tests := []struct {
		name, method, path, body, field string
	}{
		{
			name: "resource create with roles", method: http.MethodPost, path: resourcesPath,
			body: `{"key": "folder", "name": "F", "actions": {}, "roles": {}}`, field: "roles",
		},
		{
			name: "resource update with relations", method: http.MethodPatch,
			path: resourcesPath + "/document", body: `{"relations": {}}`, field: "relations",
		},
		{
			name: "role create with granted_to", method: http.MethodPost, path: rolesPath,
			body: `{"key": "editor", "name": "E", "granted_to": {}}`, field: "granted_to",
		},
		{
			name: "role create with v1compat_is_built_in", method: http.MethodPost,
			path: rolesPath, body: `{"key": "editor", "name": "E", "v1compat_is_built_in": false}`,
			field: "v1compat_is_built_in",
		},
		{
			name: "resource role update with granted_to", method: http.MethodPatch,
			path: documentRoles + "/reader", body: `{"granted_to": {}}`, field: "granted_to",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := New(rec, Resources, Roles, ResourceRoles)
			send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
				"actions": {"read": {"name": "Read"}}}`, http.StatusOK)
			send(t, m, http.MethodPost, documentRoles, `{"key": "reader", "name": "Reader"}`,
				http.StatusOK)

			send(t, m, tt.method, tt.path, tt.body, http.StatusNotImplemented)

			wantUnconfirmed(t, rec, "the body sets "+tt.field)
			wantStoredKeys(t, m, "resource_roles/document:reader", "resources/document")
		})
	}
}

// TestAttributesOfAResource checks that the attributes a resource defines and the
// ones created through the attribute routes are the same objects.
func TestAttributesOfAResource(t *testing.T) {
	m := New(t, Resources, ResourceAttributes)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {}, "attributes": {"owner": {"type": "string"}}}`, http.StatusOK)

	send(t, m, http.MethodPost, resourcesPath+"/document/attributes",
		`{"key": "pages", "type": "number"}`, http.StatusOK)
	send(t, m, http.MethodPatch, resourcesPath+"/document/attributes/owner",
		`{"description": "o"}`, http.StatusOK)

	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK), `{
		"attributes": {
			"owner": {"id": "`+ObjectID(2)+`", "key": "owner", "type": "string",
				"description": "o"},
			"pages": {"id": "`+ObjectID(3)+`", "key": "pages", "type": "number"}
		}
	}`)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document/attributes/owner", "",
		http.StatusOK), `{"resource_id": "`+ObjectID(1)+`", "resource_key": "document"}`)
}

// TestAddActionGroup checks that an action group added with AddActionGroup is in
// the resource's action_groups, survives an update of the resource and goes with
// the resource, and that AddActionGroup fails the test, changing nothing, on a group
// the API would not create.
func TestAddActionGroup(t *testing.T) {
	rec := &errorRecorder{TB: t}
	m := New(rec, Resources)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}, "write": {"name": "Write"}}}`, http.StatusOK)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "folder", "name": "Folder",
		"actions": {"list": {"name": "List"}}}`, http.StatusOK)

	m.AddActionGroup("document", "editors", "read", "write")
	m.AddActionGroup("document", "nobody")

	if got := rec.take(); len(got) != 0 {
		t.Errorf("AddActionGroup() of new groups failed the test: %q", got)
	}
	wantGroups := `{"action_groups": {"editors": ["read", "write"], "nobody": []}}`
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		wantGroups)
	wantFields(t, send(t, m, http.MethodPatch, resourcesPath+"/document",
		`{"description": "d"}`, http.StatusOK), wantGroups)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/folder", "", http.StatusOK),
		`{"action_groups": {}}`)

	for _, tt := range []struct {
		name, resource, key string
		actions             []string
		wantErr             string
	}{
		{"missing resource", "page", "editors", nil, "the resource page does not exist"},
		{"empty key", "document", "", nil, `"" is empty`},
		{"key of an action", "document", "read", nil, "already has it as its key"},
		{"key of a group", "document", "editors", []string{"read"}, "already has it"},
		{"unknown action", "document", "listers", []string{"list"}, "document has no action list"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m.AddActionGroup(tt.resource, tt.key, tt.actions...)

			got := rec.take()
			if len(got) != 1 || !strings.Contains(got[0], tt.wantErr) {
				t.Errorf("test errors = %q, want one containing %q", got, tt.wantErr)
			}
			wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "",
				http.StatusOK), wantGroups)
		})
	}

	send(t, m, http.MethodDelete, resourcesPath+"/document", "", http.StatusNoContent)
	send(t, m, http.MethodPost, resourcesPath, `{"key": "document", "name": "Document",
		"actions": {"read": {"name": "Read"}}}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, resourcesPath+"/document", "", http.StatusOK),
		`{"action_groups": {}}`)
}

// TestResourceDeleteDeletesItsData checks that a resource deleted through the API
// or with DeleteStored goes with its attributes, its roles, the relations and
// derivations that name it, and the permissions of top-level roles on it, as the
// API deletes them, so that a resource created again with the same key has none
// of them.
func TestResourceDeleteDeletesItsData(t *testing.T) {
	tests := []struct {
		name, deleted string
		delete        func(t *testing.T, m *Server, key string)
		wantKept      []string
		wantAdmin     string
	}{
		{
			name: "subject resource deleted through the API", deleted: "folder",
			delete: deleteResourceRequest,
			wantKept: []string{"resource_attributes/file:owner", "resource_roles/file:editor",
				"resources/file", "roles/admin"},
			wantAdmin: `{"permissions": ["file:read"]}`,
		},
		{
			name: "object resource deleted through the API", deleted: "file",
			delete: deleteResourceRequest,
			wantKept: []string{"resource_attributes/folder:color",
				"resource_roles/folder:manager", "resources/folder", "roles/admin"},
			wantAdmin: `{"permissions": ["folder:list"]}`,
		},
		{
			name: "subject resource deleted outside Terraform", deleted: "folder",
			delete: deleteStoredResource,
			wantKept: []string{"resource_attributes/file:owner", "resource_roles/file:editor",
				"resources/file", "roles/admin"},
			wantAdmin: `{"permissions": ["file:read"]}`,
		},
		{
			name: "object resource deleted outside Terraform", deleted: "file",
			delete: deleteStoredResource,
			wantKept: []string{"resource_attributes/folder:color",
				"resource_roles/folder:manager", "resources/folder", "roles/admin"},
			wantAdmin: `{"permissions": ["folder:list"]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, Resources, ResourceAttributes, Roles, ResourceRoles, ResourceRelations,
				ImplicitGrants)
			resources := map[string]string{
				"folder": `{"key": "folder", "name": "Folder", "actions": {"list": {"name": "L"}}}`,
				"file":   `{"key": "file", "name": "File", "actions": {"read": {"name": "R"}}}`,
			}
			for _, key := range []string{"folder", "file"} {
				send(t, m, http.MethodPost, resourcesPath, resources[key], http.StatusOK)
			}
			send(t, m, http.MethodPost, resourcesPath+"/folder/attributes",
				`{"key": "color", "type": "string"}`, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath+"/file/attributes",
				`{"key": "owner", "type": "string"}`, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath+"/folder/roles",
				`{"key": "manager", "name": "M", "permissions": ["list"]}`, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath+"/file/roles",
				`{"key": "editor", "name": "E", "permissions": ["read"]}`, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath+"/file/relations",
				`{"key": "parent", "name": "P", "subject_resource": "folder"}`, http.StatusOK)
			send(t, m, http.MethodPost, resourcesPath+"/file/roles/editor/implicit_grants",
				`{"role": "manager", "on_resource": "folder", "linked_by_relation": "parent"}`,
				http.StatusOK)
			send(t, m, http.MethodPost, rolesPath, `{"key": "admin", "name": "A",
				"permissions": ["file:read", "folder:list"]}`, http.StatusOK)

			tt.delete(t, m, tt.deleted)

			wantStoredKeys(t, m, tt.wantKept...)
			wantFields(t, send(t, m, http.MethodGet, rolesPath+"/admin", "", http.StatusOK),
				tt.wantAdmin)
			send(t, m, http.MethodPost, resourcesPath, resources[tt.deleted], http.StatusOK)
			deletedPath := resourcesPath + "/" + tt.deleted
			wantFields(t, send(t, m, http.MethodGet, deletedPath, "", http.StatusOK),
				`{"attributes": {}, "action_groups": {}}`)
			send(t, m, http.MethodGet, resourcesPath+"/file/relations/parent", "",
				http.StatusNotFound)
			role := map[string]string{"folder": "manager", "file": "editor"}[tt.deleted]
			send(t, m, http.MethodGet, deletedPath+"/roles/"+role, "", http.StatusNotFound)
			created := send(t, m, http.MethodPost, deletedPath+"/roles",
				`{"key": "`+role+`", "name": "N"}`, http.StatusOK)
			wantFields(t, created, `{"permissions": [], "granted_to": null}`)
		})
	}
}

// deleteResourceRequest deletes the resource with this key through the API.
func deleteResourceRequest(t *testing.T, m *Server, key string) {
	t.Helper()
	send(t, m, http.MethodDelete, resourcesPath+"/"+key, "", http.StatusNoContent)
}

// deleteStoredResource deletes the resource with this key as a change outside
// Terraform would.
func deleteStoredResource(_ *testing.T, m *Server, key string) {
	m.DeleteStored("resources/" + key)
}

// TestAttributeTypes checks that the fake takes each of the API's eight attribute
// types, object and object_array included, in a resource's attributes, in a user
// attribute and in an update of either, and returns the type it stored.
func TestAttributeTypes(t *testing.T) {
	for _, attributeType := range []string{
		"bool", "number", "string", "time", "array", "json", "object", "object_array",
	} {
		t.Run(attributeType, func(t *testing.T) {
			m := New(t, Resources, ResourceAttributes)
			typed := `{"type": "` + attributeType + `"}`

			created := send(t, m, http.MethodPost, resourcesPath, `{"key": "document", `+
				`"name": "Document", "actions": {}, "attributes": {"profile": `+typed+`}}`,
				http.StatusOK)
			updated := send(t, m, http.MethodPatch, resourcesPath+"/document",
				`{"attributes": {"profile": `+typed+`, "history": `+typed+`}}`, http.StatusOK)
			user := send(t, m, http.MethodPost, userAttributesPath,
				`{"key": "address", "type": "`+attributeType+`"}`, http.StatusOK)
			userUpdated := send(t, m, http.MethodPatch, userAttributesPath+"/address", typed,
				http.StatusOK)

			for name, attributes := range map[string]any{
				"created": created["attributes"], "updated": updated["attributes"],
			} {
				byKey, _ := attributes.(map[string]any)
				profile, _ := byKey["profile"].(map[string]any)
				if profile["type"] != attributeType {
					t.Errorf("%s resource attribute type = %v, want %q", name, profile["type"],
						attributeType)
				}
			}
			wantFields(t, user, typed)
			wantFields(t, userUpdated, typed)
		})
	}
	m := New(t, ResourceAttributes)
	send(t, m, http.MethodPost, userAttributesPath, `{"key": "address", "type": "map"}`,
		http.StatusUnprocessableEntity)
}
