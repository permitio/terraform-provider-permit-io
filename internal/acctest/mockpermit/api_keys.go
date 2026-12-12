package mockpermit

import (
	"net/http"
	"slices"
)

const apiKeyCollection = "api_keys"

// APIKeys serves the requests that permitio_api_key and
// data.permitio_environment_api_key send through apiclient: create, get and delete
// of an API key by ID, the reads of a project and an environment by key or ID with
// which the resource finds the IDs that the create takes and the keys that an
// import sets, and the read of an environment's own key.
//
// The fake stores an API key under its name, or under its ID when it has none, so
// that a test can name it before the API gives it an ID; it fails the test on a
// second key with a name a stored one has, since it does not model two. A create
// must name OrganizationID, and the project and environment by ID: ProjectID,
// OtherProjectID or one that Projects created, and an environment of that project
// that the fake knows (see Environments), or else it answers 404. A key of the
// organization names neither, one of a project names only the project, and one of
// an environment names both; the fake fails the test on any other combination, and
// on an owner type, which the API sets to member when the body leaves it out, as it
// does not model what the API does then. Each key gets a secret that holds its ID,
// which every read returns. The spec allows a null secret, and whether the API
// returns the secret on every read is unconfirmed: TestAccProjectKeyAPIKey checks
// it. The fake does not model the key level and access level that the API needs to
// create a key, or the PDP configuration that the API adds with an environment key
// of the write or admin access level.
//
// The environment's own key, which the API gives each environment, is not stored:
// its ID and secret are EnvironmentAPIKeyID and EnvironmentAPIKeySecret of the
// environment's ID, and it is not found once the environment is gone, nor by the
// key of an environment that the fake deleted (see Environments). The
// wildcards of the project and environment routes are named project and
// environment, not proj_id and env_id as the API names them, because inScope fails
// the test for a proj_id or env_id other than the fake's, and these routes read any
// project and environment the fake knows.
var APIKeys = Routes{
	{"POST /v2/api-key", "api_keys.create (HTTP)", (*Server).createAPIKey},
	{"GET /v2/api-key/{api_key_id}", "api_keys.read (HTTP)", (*Server).getAPIKey},
	{"DELETE /v2/api-key/{api_key_id}", "api_keys.delete (HTTP)", (*Server).deleteAPIKey},
	{"GET /v2/projects/{project}", "api_keys.readProject (HTTP)", (*Server).getProject},
	{
		"GET /v2/projects/{project}/envs/{environment}", "api_keys.readEnvironment (HTTP)",
		(*Server).getEnvironment,
	},
	{
		"GET /v2/api-key/{project}/{environment}", "api_keys.readEnvironmentKey (HTTP)",
		(*Server).getEnvironmentAPIKey,
	},
}

// apiKeyFields are the fields of the body that creates an API key.
var apiKeyFields = []string{
	"organization_id", "name", "object_type", "access_level", "owner_type", "project_id",
	"environment_id",
}

// The values the API takes for an API key's object type and access level.
var (
	apiKeyObjectTypes  = []string{"org", "project", "env"}
	apiKeyAccessLevels = []string{"admin", "write", "read", "no_access"}
)

// apiKeySecretPrefix starts the secret of every API key the fake gives, as it
// starts the API's.
const apiKeySecretPrefix = "permit_key_"

// EnvironmentAPIKeyID returns the ID of the own key of the environment with ID
// environmentID, which the fake sends for it: the environment's ID with its first
// digit, which is 0 in the ID of every environment the fake knows, replaced by e.
func EnvironmentAPIKeyID(environmentID string) string {
	return "e" + environmentID[1:]
}

// EnvironmentAPIKeySecret returns the secret of the own key of the environment with
// ID environmentID.
func EnvironmentAPIKeySecret(environmentID string) string {
	return apiKeySecretPrefix + "environment" + environmentID
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, apiKeyFields...) ||
		!s.unmodelledFieldsUnset(w, r, body, "owner_type") || !s.apiKeyFieldsValid(w, body) {
		return
	}
	if !sameID(OrganizationID, str(body, "organization_id")) {
		s.refuseUnconfirmed(w, r, "the body names an organization other than the fake's")
		return
	}
	objectType, accessLevel := str(body, "object_type"), str(body, "access_level")
	if objectType == "" {
		objectType = "env"
	}
	if accessLevel == "" {
		accessLevel = "admin"
	}
	_, hasProject := body["project_id"]
	_, hasEnvironment := body["environment_id"]
	scoped := map[string][2]bool{"org": {false, false}, "project": {true, false},
		"env": {true, true}}[objectType]
	if hasProject != scoped[0] || hasEnvironment != scoped[1] {
		s.refuseUnconfirmed(w, r, "the body names a project or environment that the "+
			"object type "+objectType+" does not have")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	key := map[string]any{
		"organization_id": OrganizationID, "project_id": nil, "environment_id": nil,
		"object_type": objectType, "access_level": accessLevel, "owner_type": "member",
		"name": nil, "created_at": timestamp, "last_used_at": nil,
	}
	if hasProject {
		projectID, projectKey, found := s.projectIDKey(str(body, "project_id"))
		if !found {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
			return
		}
		key["project_id"] = projectID
		if hasEnvironment {
			_, environment, found := s.findEnvironment(projectID, projectKey,
				str(body, "environment_id"))
			if !found {
				s.writeError(w, http.StatusNotFound, "NOT_FOUND", "environment not found")
				return
			}
			key["environment_id"] = environment["id"]
		}
	}
	id := s.newID()
	key["id"], key["secret"] = id, apiKeySecretPrefix+"mock"+id
	storedKey := id
	if name, named := body["name"].(string); named {
		key["name"] = name
		storedKey = name
	}
	if _, taken := s.collection(apiKeyCollection)[storedKey]; taken {
		s.refuseUnconfirmed(w, r, "the body names a second API key "+storedKey)
		return
	}
	s.collection(apiKeyCollection)[storedKey] = key
	s.writeJSON(w, http.StatusOK, key)
}

// apiKeyFieldsValid answers 422 and returns false when the body has no
// organization ID, an object type or access level the API does not take, a name
// that is neither a string nor null, or a project or environment that is not named
// by an ID, which the API's body model takes in the form of a UUID only.
func (s *Server) apiKeyFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	problem := ""
	switch {
	case str(body, "organization_id") == "":
		problem = "organization_id is required"
	case !fieldIn(body, "object_type", apiKeyObjectTypes):
		problem = "object_type is not one of " + `"org", "project" and "env"`
	case !fieldIn(body, "access_level", apiKeyAccessLevels):
		problem = "access_level is not one of " + `"admin", "write", "read" and "no_access"`
	}
	switch body["name"].(type) {
	case nil, string:
	default:
		problem = "name is neither a string nor null"
	}
	for _, field := range []string{"project_id", "environment_id"} {
		if _, given := body[field]; given && !idForm.MatchString(str(body, field)) {
			problem = field + " is not a UUID"
		}
	}
	if problem == "" {
		return true
	}
	s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", problem)
	return false
}

// fieldIn reports whether the body leaves field out or sets it to one of values.
func fieldIn(body map[string]any, field string, values []string) bool {
	if _, given := body[field]; !given {
		return true
	}
	value, isString := body[field].(string)
	return isString && slices.Contains(values, value)
}

func (s *Server) getAPIKey(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, key, ok := s.pathAPIKey(w, r)
	if !ok {
		return
	}
	s.writeJSON(w, http.StatusOK, key)
}

func (s *Server) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	storedKey, _, ok := s.pathAPIKey(w, r)
	if !ok {
		return
	}
	delete(s.collection(apiKeyCollection), storedKey)
	w.WriteHeader(http.StatusNoContent)
}

// pathAPIKey returns the API key whose ID the path names, and the key it is stored
// under. The API takes only an ID there, so it answers 404 for a name. The caller
// holds s.mu.
func (s *Server) pathAPIKey(w http.ResponseWriter, r *http.Request) (
	string, map[string]any, bool,
) {
	for storedKey, key := range s.collection(apiKeyCollection) {
		if sameID(key["id"], r.PathValue("api_key_id")) {
			return storedKey, key, true
		}
	}
	s.writeError(w, http.StatusNotFound, "NOT_FOUND", "API key not found")
	return "", nil, false
}

// getEnvironmentAPIKey reads the own key of an environment that the fake knows, in
// a project that it knows, each by key or ID.
func (s *Server) getEnvironmentAPIKey(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deletedEnvironmentKey(w, r) {
		return
	}
	_, environment, ok := s.pathEnvironment(w, r)
	if !ok {
		return
	}
	environmentID := str(environment, "id")
	key := map[string]any{
		"id": EnvironmentAPIKeyID(environmentID), "organization_id": OrganizationID,
		"project_id": environment["project_id"], "environment_id": environmentID,
		"object_type": "env", "access_level": "admin", "owner_type": "pdp_config",
		"name": nil, "secret": EnvironmentAPIKeySecret(environmentID),
		"created_at": timestamp, "last_used_at": nil,
	}
	s.writeJSON(w, http.StatusOK, key)
}
