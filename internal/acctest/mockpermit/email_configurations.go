package mockpermit

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	emailConfigurationCollection = "email_configurations"
	// emailConfigurationKey is the key the fake stores the environment's one email
	// configuration under. An environment has a single email configuration, so the
	// collection holds one object.
	emailConfigurationKey = "config"
	// The email provider types an email configuration can be for, as the API's
	// discriminator names them.
	providerTypeSMTP    = "smtp"
	providerTypeMailgun = "mailgun"
	// The sensitive fields the API returns only masked: the SMTP password and the
	// Mailgun API key. The fake stores the value it received, so a test can assert
	// it, and returns maskedSecret in its place in every answer, as the API does.
	smtpPasswordField  = "password" //nolint:gosec // G101: a field name, not a secret.
	mailgunAPIKeyField = "api_key"  //nolint:gosec // G101: a field name, not a secret.
	// maskedSecret is what the API returns in place of the SMTP password and the
	// Mailgun API key, so a client never reads either back.
	maskedSecret = "********" //nolint:gosec // G101: a mask, not a secret.
)

// emailConfigurationFields are the body fields of each provider type, besides the
// email_provider_type discriminator. The first in each list is its secret.
var emailConfigurationFields = map[string][]string{
	providerTypeSMTP:    {smtpPasswordField, "host", "port", "username", "from_address"},
	providerTypeMailgun: {mailgunAPIKeyField, "domain", "region", "from_address"},
}

// EmailConfigurations serves the email configuration operations that
// permitio_email_configuration sends through apiclient: the upsert (POST) and the
// read (GET) of the one email configuration of the project and environment in the
// path, each by key or ID.
//
// The fake reproduces what the API does that a client must work around:
//   - The API has no create and no delete, only an upsert: a POST creates the
//     configuration when the environment has none and replaces it when it has one,
//     keeping its ID. A GET answers 404 until the first POST.
//   - The body is for one provider type, named by email_provider_type: smtp needs
//     host, port, username, password and from_address; mailgun needs api_key,
//     domain, region and from_address. A POST that names the other type's fields,
//     or leaves one out, is a 422. A POST of the other type replaces the
//     configuration with one of that type, dropping the fields of the old type.
//   - The SMTP password and the Mailgun API key are write-only: the fake stores
//     them, but returns them masked, as the API does, so no answer carries either.
var EmailConfigurations = Routes{
	{
		"POST /v2/facts/{proj_id}/{env_id}/email_configurations",
		"email_configurations.upsert (HTTP)", (*Server).upsertEmailConfiguration,
	},
	{
		"GET /v2/facts/{proj_id}/{env_id}/email_configurations",
		"email_configurations.read (HTTP)", (*Server).getEmailConfiguration,
	},
}

func (s *Server) upsertEmailConfiguration(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok {
		return
	}
	providerType, _ := body[emailProviderTypeField].(string)
	fields, known := emailConfigurationFields[providerType]
	if !known {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"email_provider_type must be "+providerTypeSMTP+" or "+providerTypeMailgun)
		return
	}
	if !s.knownFieldsOnly(w, body, append([]string{emailProviderTypeField}, fields...)...) ||
		!s.emailConfigurationFieldsValid(w, providerType, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	configs := s.collection(emailConfigurationCollection)
	id := s.newID()
	if existing, ok := configs[emailConfigurationKey]; ok {
		id = str(existing, "id")
	}
	config := map[string]any{
		"id":                   id,
		"organization_id":      OrganizationID,
		"project_id":           ProjectID,
		"environment_id":       EnvironmentID,
		emailProviderTypeField: providerType,
	}
	for _, field := range fields {
		config[field] = body[field]
	}
	configs[emailConfigurationKey] = config
	s.writeJSON(w, http.StatusOK, emailConfigurationRead(config))
}

func (s *Server) getEmailConfiguration(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	config, ok := s.collection(emailConfigurationCollection)[emailConfigurationKey]
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "email configuration not found")
		return
	}
	s.writeJSON(w, http.StatusOK, emailConfigurationRead(config))
}

// emailProviderTypeField is the discriminator field of an email configuration body
// and answer.
const emailProviderTypeField = "email_provider_type"

// emailConfigurationFieldsValid answers 422 and returns false when a field of an
// email configuration body is missing or has a type its request model does not
// allow. providerType is the body's email_provider_type, which the caller checked.
func (s *Server) emailConfigurationFieldsValid(w http.ResponseWriter, providerType string,
	body map[string]any,
) bool {
	var problems []string
	for _, field := range emailConfigurationFields[providerType] {
		value, given := body[field]
		switch {
		case !given:
			problems = append(problems, field+" is required")
		case field == "port":
			if !isWholeNumber(value) {
				problems = append(problems, "port is not a whole number")
			}
		default:
			if _, ok := value.(string); !ok {
				problems = append(problems, field+" is not a string")
			}
		}
	}
	if len(problems) == 0 {
		return true
	}
	slices.Sort(problems)
	s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
		strings.Join(problems, "; "))
	return false
}

// isWholeNumber reports whether value, a decoded JSON value, is a number without a
// fraction or exponent, as a port is.
func isWholeNumber(value any) bool {
	number, ok := value.(json.Number)
	return ok && !strings.ContainsAny(string(number), ".eE")
}

// emailConfigurationRead returns config as the API returns it, with the SMTP
// password and the Mailgun API key masked as maskedSecret, as the API returns them,
// so no answer carries either secret. The caller holds s.mu.
func emailConfigurationRead(config map[string]any) map[string]any {
	read := maps.Clone(config)
	for _, field := range []string{smtpPasswordField, mailgunAPIKeyField} {
		if _, ok := read[field]; ok {
			read[field] = maskedSecret
		}
	}
	return read
}
