package mockpermit

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

// emailTemplateTypes are the template types the API defines. The mock serves a
// template for each, and answers 404 for any other.
var emailTemplateTypes = []string{"approval_flows", "user_management", "test_email"}

// EmailTemplates serves the email template operations that permitio_email_template
// and its data source send through apiclient: a read (GET) and an update (POST) of
// the template of a type. The API has no create or delete for a template: it ships
// one per type and only updates it.
//
// The mock keeps each type's template apart from the objects StoredKeys and
// CheckEmpty count, in s.emailTemplates, so a destroy that leaves one behind is not
// a leak, as the provider's own Delete, which sends no request, leaves it. A GET of
// a type no POST has updated returns the API's defaults for it; a GET after an
// update returns the updated template. A POST stores the body's fields and returns
// the updated template. Either answers 404 for a type the API does not define.
var EmailTemplates = Routes{
	{
		"GET /v2/facts/{proj_id}/{env_id}/email_templates/{template_type}",
		"email_templates.read (HTTP)", (*Server).getEmailTemplate,
	},
	{
		"POST /v2/facts/{proj_id}/{env_id}/email_templates/{template_type}",
		"email_templates.write (HTTP)", (*Server).updateEmailTemplate,
	},
}

func (s *Server) getEmailTemplate(w http.ResponseWriter, r *http.Request) {
	templateType := r.PathValue("template_type")
	if !slices.Contains(emailTemplateTypes, templateType) {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND",
			"email template "+templateType+" not found")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeJSON(w, http.StatusOK, s.emailTemplate(templateType))
}

func (s *Server) updateEmailTemplate(w http.ResponseWriter, r *http.Request) {
	templateType := r.PathValue("template_type")
	if !slices.Contains(emailTemplateTypes, templateType) {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND",
			"email template "+templateType+" not found")
		return
	}
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "from_address", "redirect_to", "url_ttl", "subject",
		"messages") || !s.emailTemplateBodyValid(w, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	template := s.emailTemplate(templateType)
	for _, field := range []string{"from_address", "redirect_to", "url_ttl", "subject",
		"messages"} {
		template[field] = body[field]
	}
	// emailTemplateBodyValid checked that the subject is a string and that each
	// message is an object with a string message_content.
	if subject, ok := body["subject"].(string); ok {
		template["subject"] = subjectEscaper.Replace(subject)
	}
	messages, _ := body["messages"].([]any)
	for _, message := range messages {
		object, _ := message.(map[string]any)
		if content, ok := object["message_content"].(string); ok {
			object["message_content"] = documentTags.Replace(content)
		}
	}
	s.emailTemplatesStore()[templateType] = template
	s.writeJSON(w, http.StatusOK, template)
}

// subjectEscaper escapes the HTML characters of a subject, as the API does when it
// stores one.
var subjectEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;",
	`"`, "&quot;", "'", "&#x27;")

// documentTags removes the tags of an HTML document from a message, as the API's
// sanitizer does when it stores one: it keeps the markup inside them and drops the
// tags, so a message wrapped in html and body tags comes back without them.
var documentTags = strings.NewReplacer("<html>", "", "</html>", "", "<head>", "",
	"</head>", "", "<body>", "", "</body>", "")

// emailTemplate returns the template of templateType the mock holds, or the API's
// defaults for it when no update has stored one. The caller holds s.mu.
func (s *Server) emailTemplate(templateType string) map[string]any {
	if template, ok := s.emailTemplatesStore()[templateType]; ok {
		return maps.Clone(template)
	}
	return defaultEmailTemplate(templateType)
}

// defaultEmailTemplate is the template the API ships for templateType before any
// update: the scope IDs, a stable ID and placeholder fields.
func defaultEmailTemplate(templateType string) map[string]any {
	return map[string]any{
		"template_type":   templateType,
		"id":              emailTemplateID(templateType),
		"organization_id": OrganizationID,
		"project_id":      ProjectID,
		"environment_id":  EnvironmentID,
		"from_address":    "noreply@permit.io",
		"redirect_to":     "https://app.permit.io",
		"url_ttl":         "86400",
		"subject":         "Permit.io notification",
		"messages":        []any{},
	}
}

// emailTemplateID gives each template type a stable ID in the API's form, outside
// the range newID assigns, so a template's ID does not depend on what else a test
// creates.
func emailTemplateID(templateType string) string {
	return ObjectID(900 + slices.Index(emailTemplateTypes, templateType))
}

// emailTemplateBodyValid answers 422 and returns false when an email template
// update leaves out a required field or gives one the wrong type.
func (s *Server) emailTemplateBodyValid(w http.ResponseWriter, body map[string]any) bool {
	var problems []string
	for _, field := range []string{"from_address", "redirect_to", "url_ttl", "subject"} {
		if _, ok := body[field].(string); !ok {
			problems = append(problems, field+" is required and must be a string")
		}
	}
	messages, ok := body["messages"].([]any)
	if !ok {
		problems = append(problems, "messages is required and must be an array")
	}
	for _, message := range messages {
		object, isObject := message.(map[string]any)
		_, hasType := object["message_type"].(string)
		_, hasContent := object["message_content"].(string)
		if !isObject || !hasType || !hasContent {
			problems = append(problems,
				"each message must have a message_type and a message_content string")
			break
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

// emailTemplatesStore returns the updated email templates by type, creating the map
// on first use. The caller holds s.mu.
func (s *Server) emailTemplatesStore() map[string]map[string]any {
	if s.emailTemplates == nil {
		s.emailTemplates = map[string]map[string]any{}
	}
	return s.emailTemplates
}

// EmailTemplateUpdated reports whether a POST has updated the template of
// templateType, which a destroy does not undo: the API has no delete for a
// template, so the provider's Delete sends no request and leaves it in Permit.
func (s *Server) EmailTemplateUpdated(templateType string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.emailTemplatesStore()[templateType]
	return ok
}
