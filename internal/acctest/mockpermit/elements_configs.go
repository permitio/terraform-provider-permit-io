package mockpermit

import (
	"encoding/json"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const (
	elementsConfigCollection = "elements_configs"
	// elementsConfigsPackage is the provider package that sends the Elements config
	// requests itself, through apiclient.
	elementsConfigsPackage = "elements_configs"
	// unconfiguredLevel is the permission level of a role that an Elements config
	// does not show at any level.
	unconfiguredLevel = "UNCONFIGURED"
	// The fields of a stored Elements config that the API does not return: the
	// permission level of each role, by role ID, and the webhook's bearer token.
	roleLevelsField  = "role_levels"
	bearerTokenField = "webhook_bearer_token" //nolint:gosec // G101 a field name, not a token
)

// The spec's Elements types and permission levels.
var (
	elementsTypes = []string{
		"user_management", "audit_log", "approval_flow", "operation_approval",
		"approval_management",
	}
	permissionLevels = []string{
		"LEVEL_1", "LEVEL_2", "LEVEL_3", "LEVEL_4", "HIDDEN", unconfiguredLevel,
	}
)

// pythonIntForm matches a string that the API reads as a whole number in a
// setting: digits, with a sign and single underscores between them, and spaces
// around them.
var pythonIntForm = regexp.MustCompile(`^\s*[+-]?[0-9]+(?:_[0-9]+)*\s*$`)

// ElementsConfigs serves the Elements config operations that
// permitio_elements_config sends through apiclient: create, and get, update and
// delete by key or ID. The delete is on /v2/elements/{proj_id}/{env_id}/{id}, as
// in the API.
//
// The fake reproduces what the API does that a client must work around:
//   - A setting holds an integer, a string, a boolean or null. The API stores a
//     boolean as 1 or 0 and a string of digits as that number, and returns them so.
//     A number with a fraction is refused as unconfirmed.
//   - roles_to_levels names top-level roles by key or ID; an unknown one is a 404.
//     A request only adds roles or moves them to another level: a role it leaves
//     out keeps its level, and UNCONFIGURED is how a client takes a role off every
//     level. A read lists UNCONFIGURED roles too. A deleted role goes from every
//     configuration.
//   - The answers to a create and an update list the roles as they were before the
//     request: none for a create.
//   - A PATCH writes each field it leaves out: null for name and settings, false for
//     email_notifications. One that leaves out elements_type or changes it is
//     refused as unconfirmed. roles_to_levels is required.
//   - A PATCH without a webhook, or with a null one, keeps the stored webhook: the
//     API cannot remove it. With a webhook it creates or updates it. The API never
//     returns the bearer token.
//
// An operation_approval configuration adds actions and roles to the resource its
// settings name, which the fake does not model, so it refuses one as unconfirmed.
var ElementsConfigs = Routes{
	{
		"POST /v2/elements/{proj_id}/{env_id}/config",
		elementsConfigsPackage + ".create (HTTP)", (*Server).createElementsConfig,
	},
	{
		"GET /v2/elements/{proj_id}/{env_id}/config/{elements_config_id}",
		elementsConfigsPackage + ".read (HTTP)", (*Server).getElementsConfig,
	},
	{
		"PATCH /v2/elements/{proj_id}/{env_id}/config/{elements_config_id}",
		elementsConfigsPackage + ".update (HTTP)", (*Server).updateElementsConfig,
	},
	{
		"DELETE /v2/elements/{proj_id}/{env_id}/{elements_config_id}",
		elementsConfigsPackage + ".delete (HTTP)", (*Server).deleteElementsConfig,
	},
}

func (s *Server) createElementsConfig(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "key", "name", "elements_type", "settings",
		"email_notifications", "roles_to_levels", "webhook") {
		return
	}
	key := str(body, "key")
	_, hasName := body["name"].(string)
	_, hasSettings := body["settings"].(map[string]any)
	_, hasLevels := body["roles_to_levels"].(map[string]any)
	if !apiKeyForm.MatchString(key) || !hasName || !hasSettings || !hasLevels {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key, name, elements_type, settings and roles_to_levels are required, and key "+
				"holds only letters, digits, - and _")
		return
	}
	if !s.elementsConfigFieldsValid(w, body) {
		return
	}
	if body["elements_type"] == "operation_approval" {
		s.refuseUnconfirmed(w, r, "the body creates an operation_approval configuration, "+
			"which adds actions and roles to a resource,")
		return
	}
	settings, ok := s.storedSettings(w, r, body["settings"])
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	configs := s.collection(elementsConfigCollection)
	if _, exists := configs[key]; exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
			"Elements config "+key+" already exists")
		return
	}
	levels, ok := s.roleLevels(w, body["roles_to_levels"])
	if !ok {
		return
	}
	config := s.newObject()
	config["key"] = key
	config["name"] = body["name"]
	config["elements_type"] = body["elements_type"]
	config["settings"] = settings
	config["email_notifications"] = false
	if notify, given := body["email_notifications"]; given && notify != nil {
		config["email_notifications"] = notify
	}
	config["is_active"] = false
	config["webhook"] = nil
	config[roleLevelsField] = map[string]any{}
	if webhook, given := body["webhook"].(map[string]any); given {
		s.setWebhook(config, webhook)
	}
	answer := s.elementsConfigRead(config)
	config[roleLevelsField] = levels
	configs[key] = config
	s.writeJSON(w, http.StatusOK, answer)
}

func (s *Server) getElementsConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, config, ok := s.pathElementsConfig(w, r); ok {
		s.writeJSON(w, http.StatusOK, s.elementsConfigRead(config))
	}
}

// updateElementsConfig writes the fields of the body, and those it leaves out; see
// ElementsConfigs.
func (s *Server) updateElementsConfig(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "name", "elements_type", "settings",
		"email_notifications", "roles_to_levels", "webhook") ||
		!s.elementsConfigFieldsValid(w, body) {
		return
	}
	if _, given := body["roles_to_levels"].(map[string]any); !given {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"roles_to_levels is required")
		return
	}
	settings, ok := s.storedSettings(w, r, body["settings"])
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, config, ok := s.pathElementsConfig(w, r)
	if !ok {
		return
	}
	if elementsType, given := body["elements_type"]; !given || elementsType == nil ||
		elementsType != config["elements_type"] {
		s.refuseUnconfirmed(w, r, "the body leaves out elements_type or changes it")
		return
	}
	levels, ok := s.roleLevels(w, body["roles_to_levels"])
	if !ok {
		return
	}
	rolesBefore := s.elementsConfigRead(config)["roles_to_levels"]
	config["name"] = body["name"]
	config["settings"] = settings
	config["email_notifications"] = false
	if notify, given := body["email_notifications"]; given && notify != nil {
		config["email_notifications"] = notify
	}
	stored, _ := config[roleLevelsField].(map[string]any)
	if stored == nil {
		stored = map[string]any{}
		config[roleLevelsField] = stored
	}
	maps.Copy(stored, levels)
	if webhook, given := body["webhook"].(map[string]any); given {
		s.setWebhook(config, webhook)
	}
	answer := s.elementsConfigRead(config)
	answer["roles_to_levels"] = rolesBefore
	s.writeJSON(w, http.StatusOK, answer)
}

func (s *Server) deleteElementsConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	storedKey, _, ok := s.pathElementsConfig(w, r)
	if !ok {
		return
	}
	delete(s.collection(elementsConfigCollection), storedKey)
	w.WriteHeader(http.StatusNoContent)
}

// pathElementsConfig returns the Elements config that the request path names by
// key or ID, and the key it is stored under, or writes a 404 and returns false. The
// caller holds s.mu.
func (s *Server) pathElementsConfig(w http.ResponseWriter, r *http.Request) (
	storedKey string, config map[string]any, ok bool,
) {
	config, ok = s.find(elementsConfigCollection, r.PathValue("elements_config_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "Elements config not found")
		return "", nil, false
	}
	return str(config, "key"), config, true
}

// elementsConfigFieldsValid answers 422 and returns false when a field of an
// Elements config body has a type or value its request model does not allow. A
// missing or null field passes here.
func (s *Server) elementsConfigFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	var problems []string
	if name := body["name"]; name != nil {
		if _, ok := name.(string); !ok {
			problems = append(problems, "name is not a string")
		}
	}
	if elementsType := body["elements_type"]; elementsType != nil {
		if text, ok := elementsType.(string); !ok || !slices.Contains(elementsTypes, text) {
			problems = append(problems, "elements_type is not an Elements type")
		}
	}
	if notify := body["email_notifications"]; notify != nil {
		if _, ok := notify.(bool); !ok {
			problems = append(problems, "email_notifications is not a boolean")
		}
	}
	if settings := body["settings"]; settings != nil {
		object, ok := settings.(map[string]any)
		for _, value := range object {
			switch value.(type) {
			case nil, string, bool, json.Number:
			default:
				ok = false
			}
		}
		if !ok {
			problems = append(problems,
				"settings is not an object of integers, strings, booleans and nulls")
		}
	}
	if levels := body["roles_to_levels"]; levels != nil {
		object, ok := levels.(map[string]any)
		for level, roles := range object {
			_, isList := stringList(roles)
			ok = ok && isList && slices.Contains(permissionLevels, level)
		}
		if !ok {
			problems = append(problems,
				"roles_to_levels is not an object of role lists by permission level")
		}
	}
	if webhook := body["webhook"]; webhook != nil {
		object, ok := webhook.(map[string]any)
		if url, given := object["url"]; given {
			_, isString := url.(string)
			ok = ok && isString
		}
		if token := object["bearer_token"]; token != nil {
			_, isString := token.(string)
			ok = ok && isString
		}
		for field := range object {
			ok = ok && (field == "url" || field == "bearer_token")
		}
		if !ok {
			problems = append(problems, "webhook is not a url and a bearer_token")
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

// storedSettings returns the settings of a body, checked with
// elementsConfigFieldsValid, as the API stores them: a boolean as 1 or 0 and a
// string of digits as that number. Settings left out or null are stored as null.
// It fails the test, answers 501 and returns false for a number with a fraction.
func (s *Server) storedSettings(w http.ResponseWriter, r *http.Request, value any) (
	any, bool,
) {
	settings, ok := value.(map[string]any)
	if !ok {
		return nil, true
	}
	stored := map[string]any{}
	for name, setting := range settings {
		switch setting := setting.(type) {
		case bool:
			stored[name] = json.Number("0")
			if setting {
				stored[name] = json.Number("1")
			}
		case string:
			stored[name] = setting
			if pythonIntForm.MatchString(setting) {
				stored[name] = json.Number(pythonInt(setting))
			}
		case json.Number:
			if strings.ContainsAny(string(setting), ".eE") {
				s.refuseUnconfirmed(w, r, "the setting "+name+" is the number "+
					string(setting)+", which is not written as an integer")
				return nil, false
			}
			stored[name] = setting
		default:
			stored[name] = setting
		}
	}
	return stored, true
}

// pythonInt returns text, which pythonIntForm matches, as the integer the API reads
// it as, without its spaces, underscores, + sign and leading zeros.
func pythonInt(text string) string {
	digits := strings.ReplaceAll(strings.TrimSpace(text), "_", "")
	sign := ""
	if digits[0] == '-' || digits[0] == '+' {
		if digits[0] == '-' {
			sign = "-"
		}
		digits = digits[1:]
	}
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return "0"
	}
	return sign + digits
}

// roleLevels returns the permission level of each role that value, the
// roles_to_levels of a body checked with elementsConfigFieldsValid, names, by role
// ID. It answers 404 and returns false when value names a role that does not
// exist. The caller holds s.mu.
func (s *Server) roleLevels(w http.ResponseWriter, value any) (map[string]any, bool) {
	levels := map[string]any{}
	byLevel, _ := value.(map[string]any)
	for _, level := range permissionLevels {
		names, _ := stringList(byLevel[level])
		for _, name := range names {
			role, ok := s.find(roleCollection, name)
			if !ok {
				s.writeError(w, http.StatusNotFound, "NOT_FOUND", "role "+name+" not found")
				return nil, false
			}
			levels[str(role, "id")] = level
		}
	}
	return levels, true
}

// setWebhook creates or updates the webhook of config from webhook, a webhook of a
// body checked with elementsConfigFieldsValid. A field it leaves out keeps its
// value. The caller holds s.mu.
func (s *Server) setWebhook(config, webhook map[string]any) {
	stored, _ := config["webhook"].(map[string]any)
	if stored == nil {
		stored = s.newObject()
		stored["type"] = "elements"
		config["webhook"] = stored
	}
	if url, given := webhook["url"]; given {
		stored["url"] = url
	}
	if token, given := webhook["bearer_token"]; given {
		config[bearerTokenField] = token
	}
}

// elementsConfigRead returns config as the API returns it: without the bearer
// token, and with the roles that have a level listed by level. The caller holds
// s.mu.
func (s *Server) elementsConfigRead(config map[string]any) map[string]any {
	read := maps.Clone(config)
	delete(read, roleLevelsField)
	delete(read, bearerTokenField)
	if webhook, ok := config["webhook"].(map[string]any); ok {
		read["webhook"] = maps.Clone(webhook)
	}
	byLevel := map[string]any{}
	levels, _ := config[roleLevelsField].(map[string]any)
	roles := s.collection(roleCollection)
	for _, key := range slices.Sorted(maps.Keys(roles)) {
		role := roles[key]
		level, ok := levels[str(role, "id")].(string)
		if !ok {
			continue
		}
		listed, _ := byLevel[level].([]any)
		byLevel[level] = append(listed, map[string]any{
			"id": role["id"], "key": role["key"], "name": role["name"],
			"resource_id": tenantResourceID,
		})
	}
	read["roles_to_levels"] = byLevel
	return read
}

// tenantResourceID is the resource_id the fake gives a top-level role in an
// Elements config: the API's top-level roles belong to its tenant resource.
var tenantResourceID = ObjectID(0)
