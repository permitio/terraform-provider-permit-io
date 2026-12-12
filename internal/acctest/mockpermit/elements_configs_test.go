package mockpermit

import (
	"net/http"
	"testing"
)

const (
	elementsPath       = "/v2/elements/" + ProjectID + "/" + EnvironmentID
	elementsConfigPath = elementsPath + "/config"
)

// newElementsServer starts a fake that serves roles and Elements configs, with the
// top-level roles admin and viewer, whose IDs are 1 and 2.
func newElementsServer(t *testing.T, rec *errorRecorder) *Server {
	t.Helper()
	m := New(rec, Roles, ElementsConfigs)
	for _, key := range []string{"admin", "viewer"} {
		send(t, m, http.MethodPost, rolesPath, `{"key": "`+key+`", "name": "`+key+`"}`,
			http.StatusOK)
	}
	return m
}

// webhookJSON is the webhook with url and ID 4, the first webhook a test of
// newElementsServer creates, as the API returns it.
func webhookJSON(url string) string {
	return `{"id": "` + ObjectID(4) + `", "type": "elements", "url": "` + url + `",
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"}`
}

// adminRole and viewerRole are the roles of newElementsServer as an Elements config
// lists them.
var (
	adminRole = `{"id": "` + ObjectID(1) + `", "key": "admin", "name": "admin",
		"resource_id": "` + ObjectID(0) + `"}`
	viewerRole = `{"id": "` + ObjectID(2) + `", "key": "viewer", "name": "viewer",
		"resource_id": "` + ObjectID(0) + `"}`
)

// TestElementsConfigState checks that an Elements config is created, read, updated
// and deleted the way the API does it: by key or ID; with booleans and strings of
// digits stored as numbers; with roles listed by level only after the request that
// set them, and only moved, never removed, by an update; and with the bearer token
// stored but never returned.
func TestElementsConfigState(t *testing.T) {
	m := newElementsServer(t, &errorRecorder{TB: t})

	created := send(t, m, http.MethodPost, elementsConfigPath, `{"key": "users",
		"name": "Users", "elements_type": "user_management",
		"settings": {"color": "#fff", "rows": 10, "compact": true, "dense": false,
			"code": " +0_12 ", "empty": null},
		"roles_to_levels": {"LEVEL_1": ["admin"], "HIDDEN": ["`+ObjectID(2)+`"]},
		"webhook": {"url": "https://hooks.example.com", "bearer_token": "s3cret"}}`,
		http.StatusOK)

	wantStored := `{
		"id": "` + ObjectID(3) + `", "key": "users", "name": "Users",
		"elements_type": "user_management", "email_notifications": false,
		"is_active": false,
		"settings": {"color": "#fff", "rows": 10, "compact": 1, "dense": 0, "code": 12,
			"empty": null},
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantStored)
	wantFields(t, created, `{"roles_to_levels": {},
		"webhook": `+webhookJSON("https://hooks.example.com")+`}`)
	if _, returned := created[bearerTokenField]; returned {
		t.Errorf("the create answer has the bearer token: %v", created)
	}
	wantLevels := `{"roles_to_levels": {"LEVEL_1": [` + adminRole + `],
		"HIDDEN": [` + viewerRole + `]}}`
	for _, path := range []string{
		elementsConfigPath + "/users", elementsConfigPath + "/" + dashedID(ObjectID(3)),
	} {
		read := send(t, m, http.MethodGet, path, "", http.StatusOK)
		wantFields(t, read, wantStored)
		wantFields(t, read, wantLevels)
		if _, returned := read[bearerTokenField]; returned {
			t.Errorf("GET %s answered with the bearer token: %v", path, read)
		}
	}

	updated := send(t, m, http.MethodPatch, elementsConfigPath+"/users", `{
		"name": "People", "elements_type": "user_management", "settings": {},
		"email_notifications": true,
		"roles_to_levels": {"LEVEL_2": ["viewer"]},
		"webhook": {"url": "https://other.example.com", "bearer_token": null}}`,
		http.StatusOK)
	wantFields(t, updated, `{"name": "People", "settings": {}, "email_notifications": true,
		"webhook": `+webhookJSON("https://other.example.com")+`}`)
	wantFields(t, updated, wantLevels)
	wantFields(t, send(t, m, http.MethodGet, elementsConfigPath+"/users", "", http.StatusOK),
		`{"roles_to_levels": {"LEVEL_1": [`+adminRole+`], "LEVEL_2": [`+viewerRole+`]}}`)
	checkStoredJSON(t, m, "elements_configs/users", bearerTokenField, "null")

	send(t, m, http.MethodPatch, elementsConfigPath+"/users", `{
		"elements_type": "user_management", "webhook": null,
		"roles_to_levels": {"UNCONFIGURED": ["admin"]}}`, http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, elementsConfigPath+"/users", "", http.StatusOK),
		`{"name": null, "settings": null, "email_notifications": false,
		"webhook": `+webhookJSON("https://other.example.com")+`,
		"roles_to_levels": {"UNCONFIGURED": [`+adminRole+`], "LEVEL_2": [`+viewerRole+`]}}`)

	send(t, m, http.MethodDelete, rolesPath+"/viewer", "", http.StatusNoContent)
	wantFields(t, send(t, m, http.MethodGet, elementsConfigPath+"/users", "", http.StatusOK),
		`{"roles_to_levels": {"UNCONFIGURED": [`+adminRole+`]}}`)

	send(t, m, http.MethodDelete, elementsPath+"/users", "", http.StatusNoContent)
	send(t, m, http.MethodGet, elementsConfigPath+"/users", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, elementsPath+"/users", "", http.StatusNotFound)
	wantStoredKeys(t, m, "roles/admin")
}

// TestElementsConfigWithoutWebhook checks that a config created without a webhook
// and without email_notifications has none, that an update with a webhook creates
// one, and that a config created with email_notifications true has them.
func TestElementsConfigWithoutWebhook(t *testing.T) {
	m := newElementsServer(t, &errorRecorder{TB: t})

	created := send(t, m, http.MethodPost, elementsConfigPath, `{"key": "logs",
		"name": "Logs", "elements_type": "audit_log", "settings": {},
		"roles_to_levels": {}}`, http.StatusOK)
	wantFields(t, created, `{"webhook": null, "email_notifications": false,
		"roles_to_levels": {}}`)

	send(t, m, http.MethodPatch, elementsConfigPath+"/logs", `{"name": "Logs",
		"elements_type": "audit_log", "settings": {}, "roles_to_levels": {},
		"webhook": {"url": "https://hooks.example.com", "bearer_token": "t"}}`,
		http.StatusOK)
	wantFields(t, send(t, m, http.MethodGet, elementsConfigPath+"/logs", "", http.StatusOK),
		`{"webhook": `+webhookJSON("https://hooks.example.com")+`}`)
	checkStoredJSON(t, m, "elements_configs/logs", bearerTokenField, `"t"`)

	notifying := send(t, m, http.MethodPost, elementsConfigPath, `{"key": "approvals",
		"name": "Approvals", "elements_type": "approval_flow", "settings": {},
		"roles_to_levels": {}, "email_notifications": true}`, http.StatusOK)
	wantFields(t, notifying, `{"email_notifications": true}`)
}

// TestElementsConfigRejectedRequests checks that the fake answers a request the API
// rejects with the API's status and changes nothing, and that it fails the test on
// a request whose effect on the API is unconfirmed.
func TestElementsConfigRejectedRequests(t *testing.T) {
	const valid = `"name": "N", "elements_type": "user_management", "settings": {},
		"roles_to_levels": {}`
	config := elementsConfigPath + "/users"
	tests := []struct {
		name, method, path, body string
		wantStatus               int
		// unconfirmed is what the test error that calls the request unconfirmed
		// says, for a 501.
		unconfirmed string
	}{
		{name: "create without settings", method: http.MethodPost, path: elementsConfigPath,
			body: `{"key": "k", "name": "N", "elements_type": "audit_log",
				"roles_to_levels": {}}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "create without roles_to_levels", method: http.MethodPost,
			path: elementsConfigPath, body: `{"key": "k", "name": "N",
				"elements_type": "audit_log", "settings": {}}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a key the spec does not allow", method: http.MethodPost,
			path: elementsConfigPath, body: `{"key": "a b", ` + valid + `}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an unknown type", method: http.MethodPost, path: elementsConfigPath,
			body: `{"key": "k", "name": "N", "elements_type": "login", "settings": {},
				"roles_to_levels": {}}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an unknown field", method: http.MethodPost, path: elementsConfigPath,
			body:       `{"key": "k", "is_active": true, ` + valid + `}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a nested setting", method: http.MethodPost, path: elementsConfigPath,
			body: `{"key": "k", "name": "N", "elements_type": "audit_log",
				"settings": {"a": {"b": 1}}, "roles_to_levels": {}}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an unknown level", method: http.MethodPost, path: elementsConfigPath,
			body: `{"key": "k", "name": "N", "elements_type": "audit_log", "settings": {},
				"roles_to_levels": {"LEVEL_5": ["admin"]}}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a webhook field the spec does not have", method: http.MethodPost,
			path: elementsConfigPath, body: `{"key": "k", ` + valid + `,
				"webhook": {"url": "https://h", "secret": "x"}}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an unknown role", method: http.MethodPost, path: elementsConfigPath,
			body: `{"key": "k", "name": "N", "elements_type": "audit_log", "settings": {},
				"roles_to_levels": {"LEVEL_1": ["editor"]}}`, wantStatus: http.StatusNotFound},
		{name: "create with the key of a config", method: http.MethodPost,
			path: elementsConfigPath, body: `{"key": "users", ` + valid + `}`,
			wantStatus: http.StatusConflict},
		{name: "create an operation approval config", method: http.MethodPost,
			path: elementsConfigPath, body: `{"key": "k", "name": "N",
				"elements_type": "operation_approval", "settings": {"resource": "document"},
				"roles_to_levels": {}}`,
			wantStatus: http.StatusNotImplemented, unconfirmed: "operation_approval"},
		{name: "create with a setting that has a fraction", method: http.MethodPost,
			path: elementsConfigPath, body: `{"key": "k", "name": "N",
				"elements_type": "audit_log", "settings": {"ratio": 1.5},
				"roles_to_levels": {}}`,
			wantStatus: http.StatusNotImplemented, unconfirmed: "1.5"},
		{name: "update without roles_to_levels", method: http.MethodPatch, path: config,
			body:       `{"name": "N", "elements_type": "user_management"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "update with the key", method: http.MethodPatch, path: config,
			body: `{"key": "people", ` + valid + `}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "update an unknown config", method: http.MethodPatch,
			path: elementsConfigPath + "/people", body: `{` + valid + `}`,
			wantStatus: http.StatusNotFound},
		{name: "update with an unknown role", method: http.MethodPatch, path: config,
			body: `{"name": "N", "elements_type": "user_management", "settings": {},
				"roles_to_levels": {"LEVEL_1": ["editor"]}}`, wantStatus: http.StatusNotFound},
		{name: "update without elements_type", method: http.MethodPatch, path: config,
			body:       `{"name": "N", "settings": {}, "roles_to_levels": {}}`,
			wantStatus: http.StatusNotImplemented, unconfirmed: "elements_type"},
		{name: "update to another type", method: http.MethodPatch, path: config,
			body: `{"name": "N", "elements_type": "audit_log", "settings": {},
				"roles_to_levels": {}}`,
			wantStatus: http.StatusNotImplemented, unconfirmed: "elements_type"},
		{name: "delete an unknown config", method: http.MethodDelete,
			path: elementsPath + "/people", wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newElementsServer(t, rec)
			send(t, m, http.MethodPost, elementsConfigPath, `{"key": "users", "name": "Users",
				"elements_type": "user_management", "settings": {"color": "red"},
				"roles_to_levels": {"LEVEL_1": ["admin"]}}`, http.StatusOK)

			send(t, m, tt.method, tt.path, tt.body, tt.wantStatus)

			if tt.unconfirmed != "" {
				wantUnconfirmed(t, rec, tt.unconfirmed)
			} else if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none for a request the API rejects", got)
			}
			wantStoredKeys(t, m, "elements_configs/users", "roles/admin", "roles/viewer")
			wantFields(t, send(t, m, http.MethodGet, config, "", http.StatusOK),
				`{"name": "Users", "settings": {"color": "red"},
				"roles_to_levels": {"LEVEL_1": [`+adminRole+`]}}`)
		})
	}
}

// TestPythonInt checks the number the fake stores a string of digits as.
func TestPythonInt(t *testing.T) {
	for text, want := range map[string]string{
		"12": "12", " +0_12 ": "12", "-007": "-7", "000": "0", "-0": "0", "1_000": "1000",
	} {
		if !pythonIntForm.MatchString(text) {
			t.Errorf("pythonIntForm does not match %q", text)
		}
		if got := pythonInt(text); got != want {
			t.Errorf("pythonInt(%q) = %q, want %q", text, got, want)
		}
	}
	for _, text := range []string{"", "1_", "_1", "1__0", "1.0", "0x1", "#fff", "1 2"} {
		if pythonIntForm.MatchString(text) {
			t.Errorf("pythonIntForm matches %q, which the API keeps a string", text)
		}
	}
}

// checkStoredJSON fails the test unless the field of the stored object encodes as
// want.
func checkStoredJSON(t *testing.T, m *Server, stored, field, want string) {
	t.Helper()
	if err := m.CheckStoredJSON(stored, field, want)(nil); err != nil {
		t.Error(err)
	}
}
