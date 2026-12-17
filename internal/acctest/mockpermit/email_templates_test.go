package mockpermit

import (
	"encoding/json"
	"net/http"
	"testing"
)

const emailTemplatesBase = "/v2/facts/" + ProjectID + "/" + EnvironmentID + "/email_templates/"

// decodeEmailTemplate decodes a template body the mock returned.
func decodeEmailTemplate(t *testing.T, body string) map[string]any {
	t.Helper()
	var template map[string]any
	if err := json.Unmarshal([]byte(body), &template); err != nil {
		t.Fatalf("decoding the template %q: %v", body, err)
	}
	return template
}

// TestEmailTemplateReadReturnsDefaults checks that a GET of a template no POST has
// updated returns the API's defaults for it, with the scope IDs and a stable ID.
func TestEmailTemplateReadReturnsDefaults(t *testing.T) {
	m := New(t, EmailTemplates)

	status, body := call(t, m, http.MethodGet, emailTemplatesBase+"user_management", bearer, "")
	if status != http.StatusOK {
		t.Fatalf("GET of an un-updated template: status %d, body %s", status, body)
	}
	template := decodeEmailTemplate(t, body)
	for field, want := range map[string]string{
		"template_type":   "user_management",
		"id":              emailTemplateID("user_management"),
		"organization_id": OrganizationID,
		"project_id":      ProjectID,
		"environment_id":  EnvironmentID,
	} {
		if got := template[field]; got != want {
			t.Errorf("default template %s = %v, want %q", field, got, want)
		}
	}
	if m.EmailTemplateUpdated("user_management") {
		t.Error("EmailTemplateUpdated is true before any update")
	}
}

// TestEmailTemplateUpdateIsStateful checks that a POST stores the body's fields and
// returns the updated template, and that a later GET returns the stored template,
// not the defaults.
func TestEmailTemplateUpdateIsStateful(t *testing.T) {
	m := New(t, EmailTemplates)
	update := `{"from_address": "a@b.co", "redirect_to": "https://x.example",
		"url_ttl": "60", "subject": "Hi",
		"messages": [{"message_type": "test_email", "message_content": "Body"}]}`

	status, body := call(t, m, http.MethodPost, emailTemplatesBase+"test_email", bearer, update)
	if status != http.StatusOK {
		t.Fatalf("POST of a template: status %d, body %s", status, body)
	}
	written := decodeEmailTemplate(t, body)
	if written["subject"] != "Hi" || written["from_address"] != "a@b.co" {
		t.Errorf("the update returned %s, want the posted fields", body)
	}
	if !m.EmailTemplateUpdated("test_email") {
		t.Error("EmailTemplateUpdated is false after an update")
	}

	status, body = call(t, m, http.MethodGet, emailTemplatesBase+"test_email", bearer, "")
	if status != http.StatusOK {
		t.Fatalf("GET after an update: status %d, body %s", status, body)
	}
	read := decodeEmailTemplate(t, body)
	if read["subject"] != "Hi" || read["url_ttl"] != "60" {
		t.Errorf("GET after an update returned %s, want the posted fields", body)
	}
	if keys := m.StoredKeys(); len(keys) != 0 {
		t.Errorf("the mock counts the updated template in StoredKeys: %q", keys)
	}
	if err := m.CheckEmpty(nil); err != nil {
		t.Errorf("CheckEmpty after an update: %v, want nil; templates must not count", err)
	}
}

// TestEmailTemplateUnknownTypeNotFound checks that the mock answers 404 for a
// template type the API does not define, on a read and on an update.
func TestEmailTemplateUnknownTypeNotFound(t *testing.T) {
	m := New(t, EmailTemplates)
	update := `{"from_address": "a@b.co", "redirect_to": "https://x.example",
		"url_ttl": "60", "subject": "Hi", "messages": []}`

	for _, tt := range []struct {
		method, body string
	}{
		{http.MethodGet, ""},
		{http.MethodPost, update},
	} {
		status, body := call(t, m, tt.method, emailTemplatesBase+"welcome_flow", bearer, tt.body)
		if status != http.StatusNotFound {
			t.Errorf("%s of an unknown template type: status %d, want 404; body %s",
				tt.method, status, body)
		}
	}
}

// TestEmailTemplateUpdateRejectsMissingField checks that the mock answers 422 when
// an update leaves out a required field.
func TestEmailTemplateUpdateRejectsMissingField(t *testing.T) {
	m := New(t, EmailTemplates)
	update := `{"from_address": "a@b.co", "redirect_to": "https://x.example",
		"messages": []}`

	status, body := call(t, m, http.MethodPost, emailTemplatesBase+"approval_flows", bearer,
		update)
	if status != http.StatusUnprocessableEntity {
		t.Errorf("POST without url_ttl or subject: status %d, want 422; body %s", status, body)
	}
}

// TestEmailTemplateIDsFollowTypeOrder checks that each template type has its own
// stable ID, counting up from ObjectID(900) in the order the API lists the types, so
// that two templates never share an ID.
func TestEmailTemplateIDsFollowTypeOrder(t *testing.T) {
	m := New(t, EmailTemplates)

	for i, templateType := range []string{"approval_flows", "user_management", "test_email"} {
		status, body := call(t, m, http.MethodGet, emailTemplatesBase+templateType, bearer, "")
		if status != http.StatusOK {
			t.Fatalf("GET of %s: status %d, body %s", templateType, status, body)
		}
		if got, want := decodeEmailTemplate(t, body)["id"], ObjectID(900+i); got != want {
			t.Errorf("template %s has ID %v, want %s", templateType, got, want)
		}
	}
}
