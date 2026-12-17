package mockpermit

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const emailConfigurationsBase = "/v2/facts/" + ProjectID + "/" + EnvironmentID +
	"/email_configurations"

const (
	smtpBodyJSON = `{"email_provider_type": "smtp", "host": "smtp.example.com", "port": 587,
		"username": "mailer", "password": "pw-fake", "from_address": "a@b.co"}`
	mailgunBodyJSON = `{"email_provider_type": "mailgun", "api_key": "key-fake",
		"domain": "mg.example.com", "region": "eu", "from_address": "a@b.co"}`
)

// decodeEmailConfiguration decodes a configuration body the mock returned.
func decodeEmailConfiguration(t *testing.T, body string) map[string]any {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(body), &config); err != nil {
		t.Fatalf("decoding the configuration %q: %v", body, err)
	}
	return config
}

// TestEmailConfigurationReadBeforeUpsertNotFound checks that a GET answers 404 until
// the first POST, as the API does for an environment with no configuration.
func TestEmailConfigurationReadBeforeUpsertNotFound(t *testing.T) {
	m := New(t, EmailConfigurations)

	status, body := call(t, m, http.MethodGet, emailConfigurationsBase, bearer, "")
	if status != http.StatusNotFound {
		t.Errorf("GET before any POST: status %d, want 404; body %s", status, body)
	}
}

// TestEmailConfigurationUpsertKeepsIDAndMasksSecrets checks that a POST of another
// body replaces the configuration but keeps its ID, that a POST of the other
// provider type drops the old type's fields, and that every answer returns the
// secret masked, never its value.
func TestEmailConfigurationUpsertKeepsIDAndMasksSecrets(t *testing.T) {
	m := New(t, EmailConfigurations)

	status, body := call(t, m, http.MethodPost, emailConfigurationsBase, bearer, smtpBodyJSON)
	if status != http.StatusOK {
		t.Fatalf("first POST: status %d, body %s", status, body)
	}
	first := decodeEmailConfiguration(t, body)
	if got := first["password"]; got != maskedSecret {
		t.Errorf("the SMTP answer returns the password as %v, want it masked as %q: %s",
			got, maskedSecret, body)
	}

	status, body = call(t, m, http.MethodPost, emailConfigurationsBase, bearer, mailgunBodyJSON)
	if status != http.StatusOK {
		t.Fatalf("POST of the other provider type: status %d, body %s", status, body)
	}
	second := decodeEmailConfiguration(t, body)
	if second["id"] != first["id"] {
		t.Errorf("the replacement has ID %v, want the first ID %v", second["id"], first["id"])
	}
	if _, kept := second["host"]; kept {
		t.Errorf("the Mailgun answer keeps the SMTP host: %s", body)
	}
	if got := second["api_key"]; got != maskedSecret {
		t.Errorf("the Mailgun answer returns the API key as %v, want it masked as %q: %s",
			got, maskedSecret, body)
	}

	status, body = call(t, m, http.MethodGet, emailConfigurationsBase, bearer, "")
	if status != http.StatusOK {
		t.Fatalf("GET after the replacement: status %d, body %s", status, body)
	}
	if got := decodeEmailConfiguration(t, body)["email_provider_type"]; got != "mailgun" {
		t.Errorf("GET after the replacement returns provider type %v, want mailgun", got)
	}
}

// TestEmailConfigurationRejectsUnknownProviderType checks that a POST naming a
// provider type the API does not define is a 422 that names the types it does.
func TestEmailConfigurationRejectsUnknownProviderType(t *testing.T) {
	m := New(t, EmailConfigurations)

	status, body := call(t, m, http.MethodPost, emailConfigurationsBase, bearer,
		`{"email_provider_type": "sendgrid"}`)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("POST of an unknown provider type: status %d, want 422; body %s", status, body)
	}
	if !strings.Contains(body, "smtp or mailgun") {
		t.Errorf("the 422 body %s does not name the provider types", body)
	}
}

// TestEmailConfigurationRejectsInvalidFields checks that a POST that leaves out a
// field, gives the port as something other than a whole number, or gives another
// field as something other than a string is a 422 that names each problem.
func TestEmailConfigurationRejectsInvalidFields(t *testing.T) {
	tests := []struct {
		name, body string
		want       []string
	}{
		{
			"a missing field",
			`{"email_provider_type": "smtp", "host": "h", "port": 587, "username": "u",
				"password": "p"}`,
			[]string{"from_address is required"},
		},
		{
			"a port that is not whole",
			`{"email_provider_type": "smtp", "host": "h", "port": 587.5, "username": "u",
				"password": "p", "from_address": "a@b.co"}`,
			[]string{"port is not a whole number"},
		},
		{
			"a port that is a string",
			`{"email_provider_type": "smtp", "host": "h", "port": "587", "username": "u",
				"password": "p", "from_address": "a@b.co"}`,
			[]string{"port is not a whole number"},
		},
		{
			"a field that is not a string",
			`{"email_provider_type": "smtp", "host": "h", "port": 587, "username": 5,
				"password": "p", "from_address": "a@b.co"}`,
			[]string{"username is not a string"},
		},
		{
			"several problems at once",
			`{"email_provider_type": "mailgun", "api_key": 1, "domain": "d", "region": "eu"}`,
			[]string{"api_key is not a string", "from_address is required"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, EmailConfigurations)

			status, body := call(t, m, http.MethodPost, emailConfigurationsBase, bearer, tt.body)
			if status != http.StatusUnprocessableEntity {
				t.Fatalf("POST with %s: status %d, want 422; body %s", tt.name, status, body)
			}
			for _, want := range tt.want {
				if !strings.Contains(body, want) {
					t.Errorf("the 422 body %s does not say %q", body, want)
				}
			}
		})
	}
}
