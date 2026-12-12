package mockpermit

import (
	"maps"
	"net/http"
)

const environmentCollection = "environments"

// builtInEnvironments are the environments of ProjectID that the fake reads but
// does not store, by ID, with their keys: the provider's own and another one.
var builtInEnvironments = map[string]string{
	EnvironmentID: EnvironmentKey, OtherEnvironmentID: OtherEnvironmentKey,
}

// Environments serves the environment operations that permitio_environment sends
// through apiclient: create in a project, and get, update and delete by key or ID.
// The project in a path is ProjectID, OtherProjectID or one that Projects created,
// by key or ID; any other is a 404. The fake stores an environment under "project
// key:environment key", so that two projects can each have an environment with one
// key, and answers 409 on a key that an environment of the project already has,
// EnvironmentKey and OtherEnvironmentKey in ProjectID included. A PATCH overwrites
// each field it has, an explicit null included. The fake does not model what the
// API adds to a new environment (a default tenant, built-in resources and a PDP
// key), the key level the API needs to create one, or the hour for which the docs
// say the API keeps a deleted environment's key, which no test confirms, and fails
// the test on a body that sets jwks or settings, which it does not model either.
// It reads EnvironmentID and OtherEnvironmentID, which ScopeLookups also serves,
// and fails the test on an update or delete of them, since the fake keeps its
// other objects in EnvironmentID. It also reads a project by key or ID, as
// ScopeLookups does, with which permitio_environment tells a project that does not
// exist from one the environment is not in. The patterns are written out whole.
//
// The API keeps the environment that a key names in a cache for an hour, and a
// delete clears only the entry by ID, so once an environment is deleted, a request
// that names a new environment of the project with the same key by that key
// resolves to the deleted one and answers 404: an update, a delete and the read of
// the environment's own API key (see APIKeys) do, while a read of the environment
// itself does not use the cache. The fake answers so for every key of an
// environment it deleted, for the rest of the test.
var Environments = Routes{
	{
		"POST " + projectPattern + "/envs", "environments.create (HTTP)",
		(*Server).createEnvironment,
	},
	{"GET " + environmentPattern, "environments.read (HTTP)", (*Server).getEnvironment},
	{"PATCH " + environmentPattern, "environments.update (HTTP)", (*Server).updateEnvironment},
	{"DELETE " + environmentPattern, "environments.delete (HTTP)", (*Server).deleteEnvironment},
	{"GET " + projectPattern, "environments.readProject (HTTP)", (*Server).getProject},
}

// environmentFields are the fields of a create or update body; the update's has no
// key.
var environmentFields = []string{
	"key", "name", "description", "custom_branch_name", "jwks", "settings",
}

func (s *Server) createEnvironment(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, environmentFields...) ||
		!s.unmodelledFieldsUnset(w, r, body, "jwks", "settings") ||
		!s.environmentFieldsValid(w, body) {
		return
	}
	key := str(body, "key")
	if !apiKeyForm.MatchString(key) {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key is required and holds only letters, digits, - and _")
		return
	}
	if _, given := body["name"]; !given {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"name is required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	projectID, projectKey, found := s.projectIDKey(r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return
	}
	if _, _, exists := s.findEnvironment(projectID, projectKey, key); exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
			"environment "+key+" already exists")
		return
	}
	environment := map[string]any{
		"id": s.newID(), "organization_id": OrganizationID, "project_id": projectID,
		"created_at": timestamp, "updated_at": timestamp, "description": nil,
		"custom_branch_name": nil, "jwks": nil, "settings": map[string]any{},
	}
	maps.Copy(environment, body)
	s.collection(environmentCollection)[childKey(projectKey, key)] = environment
	s.writeJSON(w, http.StatusOK, environment)
}

// getEnvironment reads an environment that Environments created, or one of
// builtInEnvironments.
func (s *Server) getEnvironment(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, environment, ok := s.pathEnvironment(w, r)
	if !ok {
		return
	}
	s.writeJSON(w, http.StatusOK, environment)
}

// updateEnvironment overwrites each field the body has; see Environments.
func (s *Server) updateEnvironment(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, environmentFields[1:]...) ||
		!s.unmodelledFieldsUnset(w, r, body, "jwks", "settings") ||
		!s.environmentFieldsValid(w, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deletedEnvironmentKey(w, r) {
		return
	}
	storedKey, environment, ok := s.pathEnvironment(w, r)
	if !ok || !s.storedEnvironment(w, r, storedKey, "updates") {
		return
	}
	maps.Copy(environment, body)
	s.writeJSON(w, http.StatusOK, environment)
}

func (s *Server) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deletedEnvironmentKey(w, r) {
		return
	}
	storedKey, environment, ok := s.pathEnvironment(w, r)
	if !ok || !s.storedEnvironment(w, r, storedKey, "deletes") {
		return
	}
	delete(s.collection(environmentCollection), storedKey)
	s.deletedEnvironmentKeys[childKey(str(environment, "project_id"), str(environment, "key"))] =
		str(environment, "id")
	w.WriteHeader(http.StatusNoContent)
}

// deletedEnvironmentKey answers 404 and returns true when the path names by key an
// environment of its project that the fake deleted, as the API's cache of
// environments by key does; see Environments. The caller holds s.mu.
func (s *Server) deletedEnvironmentKey(w http.ResponseWriter, r *http.Request) bool {
	projectID, _, found := s.projectIDKey(r.PathValue("project"))
	if !found {
		return false
	}
	deletedID, deleted := s.deletedEnvironmentKeys[childKey(projectID,
		r.PathValue("environment"))]
	if !deleted {
		return false
	}
	s.writeError(w, http.StatusNotFound, "NOT_FOUND",
		"environment "+deletedID+" not found")
	return true
}

// environmentFieldsValid answers 422 and returns false when the body has a name
// that is not a string, which includes null, or a description or custom branch
// name that is neither a string nor null.
func (s *Server) environmentFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	if name, given := body["name"]; given {
		if _, ok := name.(string); !ok {
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				"name is not a string")
			return false
		}
	}
	for _, field := range []string{"description", "custom_branch_name"} {
		switch body[field].(type) {
		case nil, string:
		default:
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				field+" is neither a string nor null")
			return false
		}
	}
	return true
}

// pathEnvironment returns the environment that the path names, and the key it is
// stored under, or "" for one of builtInEnvironments. It answers 404 when the
// path names no project or environment the fake knows. The caller holds s.mu.
func (s *Server) pathEnvironment(w http.ResponseWriter, r *http.Request) (
	string, map[string]any, bool,
) {
	projectID, projectKey, found := s.projectIDKey(r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return "", nil, false
	}
	storedKey, environment, found := s.findEnvironment(projectID, projectKey,
		r.PathValue("environment"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "environment not found")
		return "", nil, false
	}
	return storedKey, environment, true
}

// storedEnvironment returns true when storedKey names an environment that
// Environments created. Otherwise it fails the test and answers 501, since what
// stands for the environment the fake keeps its objects in cannot change; what
// says what the request does to it.
func (s *Server) storedEnvironment(w http.ResponseWriter, r *http.Request,
	storedKey, what string,
) bool {
	if storedKey != "" {
		return true
	}
	s.refuseUnconfirmed(w, r, "the request "+what+" an environment the fake only reads")
	return false
}

// findEnvironment returns the environment whose key or ID is keyOrID in the
// project with ID projectID and key projectKey, and the key it is stored under,
// or "" for one of builtInEnvironments, which it builds. The caller holds s.mu.
func (s *Server) findEnvironment(projectID, projectKey, keyOrID string) (
	string, map[string]any, bool,
) {
	if projectID == ProjectID {
		if id, key, found := lookup(builtInEnvironments, keyOrID); found {
			return "", map[string]any{
				"key": key, "id": id, "organization_id": OrganizationID,
				"project_id": ProjectID, "name": key, "created_at": timestamp,
				"updated_at": timestamp,
			}, true
		}
	}
	for storedKey, environment := range s.collection(environmentCollection) {
		if environment["project_id"] != projectID {
			continue
		}
		if storedKey == childKey(projectKey, keyOrID) || sameID(environment["id"], keyOrID) {
			return storedKey, environment, true
		}
	}
	return "", nil, false
}
