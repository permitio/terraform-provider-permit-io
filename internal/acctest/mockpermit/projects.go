package mockpermit

import (
	"maps"
	"net/http"
	"regexp"
)

// Another project of the organization, and another environment of ProjectID, which
// the fake reads but keeps no objects in, so that a test can name a project or an
// environment that is not the API key's.
const (
	OtherProjectKey     = "mockpermit-other-project"
	OtherProjectID      = "0000000000004000a000000000000004"
	OtherEnvironmentKey = "mockpermit-other-environment"
	OtherEnvironmentID  = "0000000000004000a000000000000005"
)

// The project and environment reads name their wildcards project and environment,
// not proj_id and env_id as the API does, because inScope fails the test for a
// proj_id or env_id other than the fake's: these routes read any project or
// environment the fake knows, and answer 404 for others.
const (
	projectPattern     = "/v2/projects/{project}"
	environmentPattern = projectPattern + "/envs/{environment}"
	// scopePackage is the provider package that sends the project and environment
	// reads itself, through apiclient: internal/provider.
	scopePackage = "provider"
)

// ScopeLookups serves the reads with which the provider's Configure finds the
// project and environment that its project and environment arguments name: a
// project by key or ID, ProjectID, OtherProjectID or one that Projects created,
// and an environment of one by key or ID: EnvironmentID or OtherEnvironmentID of
// ProjectID, or one that Environments created.
var ScopeLookups = Routes{
	{"GET " + projectPattern, scopePackage + ".readProject (HTTP)", (*Server).getProject},
	{
		"GET " + environmentPattern, scopePackage + ".readEnvironment (HTTP)",
		(*Server).getEnvironment,
	},
}

const projectCollection = "projects"

// Projects serves the project operations that permitio_project sends through
// apiclient: create, and get, update and delete by key or ID. The fake stores a
// project under its key and answers 409 on a key that a project already has,
// ProjectKey and OtherProjectKey included. A PATCH overwrites each field it has,
// an explicit null included, and a DELETE deletes the environments that
// Environments created in the project too, as the API is expected to; no
// acceptance test checks it. The fake does not model the key level the API needs
// to create a project, and fails the test on a create body that does not set
// initial_environments to [], since the API then adds environments the fake does
// not model, and on a body that sets settings or active_policy_repo_id, which it
// does not model either. It reads ProjectID and OtherProjectID, which ScopeLookups
// also serves, and fails the test on an update or delete of them, since the fake
// keeps its other objects in ProjectID.
var Projects = Routes{
	{"POST /v2/projects", "projects.create (HTTP)", (*Server).createProject},
	{"GET " + projectPattern, "projects.read (HTTP)", (*Server).getProject},
	{"PATCH " + projectPattern, "projects.update (HTTP)", (*Server).updateProject},
	{"DELETE " + projectPattern, "projects.delete (HTTP)", (*Server).deleteProject},
}

// builtInProjects are the projects the fake reads but does not store, by ID, with
// their keys.
var builtInProjects = map[string]string{
	ProjectID: ProjectKey, OtherProjectID: OtherProjectKey,
}

// projectFields are the fields of a create body. An update body has the fields of
// projectUpdateFields.
var projectFields = []string{
	"key", "name", "description", "urn_namespace", "settings", "active_policy_repo_id",
	"initial_environments",
}

// projectUpdateFields are the fields of an update body.
var projectUpdateFields = []string{"name", "description", "settings", "active_policy_repo_id"}

// urnNamespaceForm is the spec's pattern for a project's URN namespace. Like the
// API, the fake matches it at the start of the value only.
var urnNamespaceForm = regexp.MustCompile(`^[a-z0-9-]{2,}`)

// lookup returns the ID and key of the object in objects, a map of keys by ID,
// whose key or ID is keyOrID.
func lookup(objects map[string]string, keyOrID string) (id, key string, found bool) {
	for id, key := range objects {
		if key == keyOrID || sameID(id, keyOrID) {
			return id, key, true
		}
	}
	return "", "", false
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, projectFields...) ||
		!s.unmodelledFieldsUnset(w, r, body, "settings", "active_policy_repo_id") ||
		!s.projectFieldsValid(w, body) {
		return
	}
	if environments, ok := body["initial_environments"].([]any); !ok || len(environments) > 0 {
		s.refuseUnconfirmed(w, r, "the body does not set initial_environments to []")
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
	if _, _, exists := s.findProject(key); exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
			"project "+key+" already exists")
		return
	}
	project := map[string]any{
		"id": s.newID(), "organization_id": OrganizationID, "created_at": timestamp,
		"updated_at": timestamp, "description": nil, "urn_namespace": nil,
		"settings": map[string]any{}, "active_policy_repo_id": nil,
	}
	delete(body, "initial_environments")
	maps.Copy(project, body)
	s.collection(projectCollection)[key] = project
	s.writeJSON(w, http.StatusOK, project)
}

// getProject reads a project that Projects created, or one of builtInProjects.
func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, project, ok := s.pathProject(w, r)
	if !ok {
		return
	}
	s.writeJSON(w, http.StatusOK, project)
}

// updateProject overwrites each field the body has; see Projects.
func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, projectUpdateFields...) ||
		!s.unmodelledFieldsUnset(w, r, body, "settings", "active_policy_repo_id") ||
		!s.projectFieldsValid(w, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	storedKey, project, ok := s.pathProject(w, r)
	if !ok || !s.storedProject(w, r, storedKey, "updates") {
		return
	}
	maps.Copy(project, body)
	s.writeJSON(w, http.StatusOK, project)
}

// deleteProject deletes the project with the environments that Environments
// created in it.
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	storedKey, project, ok := s.pathProject(w, r)
	if !ok || !s.storedProject(w, r, storedKey, "deletes") {
		return
	}
	environments := s.collection(environmentCollection)
	maps.DeleteFunc(environments, func(_ string, environment map[string]any) bool {
		return environment["project_id"] == project["id"]
	})
	delete(s.collection(projectCollection), storedKey)
	w.WriteHeader(http.StatusNoContent)
}

// projectFieldsValid answers 422 and returns false when the body has a name that
// is not a string, which includes null, a description that is neither a string
// nor null, or a URN namespace that is neither null nor a string that
// urnNamespaceForm matches.
func (s *Server) projectFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	if name, given := body["name"]; given {
		if _, ok := name.(string); !ok {
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				"name is not a string")
			return false
		}
	}
	switch body["description"].(type) {
	case nil, string:
	default:
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"description is neither a string nor null")
		return false
	}
	switch namespace := body["urn_namespace"].(type) {
	case nil:
	case string:
		if !urnNamespaceForm.MatchString(namespace) {
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				"urn_namespace does not match "+urnNamespaceForm.String())
			return false
		}
	default:
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"urn_namespace is neither a string nor null")
		return false
	}
	return true
}

// pathProject returns the project that the path names, and the key it is stored
// under, or "" for one of builtInProjects. It answers 404 when the path names no
// project the fake knows. The caller holds s.mu.
func (s *Server) pathProject(w http.ResponseWriter, r *http.Request) (
	string, map[string]any, bool,
) {
	storedKey, project, found := s.findProject(r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return "", nil, false
	}
	return storedKey, project, true
}

// storedProject returns true when storedKey names a project that Projects
// created. Otherwise it fails the test and answers 501, since the project the
// fake keeps its objects in, and the other one, cannot change; what says what the
// request does to it.
func (s *Server) storedProject(w http.ResponseWriter, r *http.Request,
	storedKey, what string,
) bool {
	if storedKey != "" {
		return true
	}
	s.refuseUnconfirmed(w, r, "the request "+what+" a project the fake only reads")
	return false
}

// findProject returns the project whose key or ID is keyOrID, and the key it is
// stored under, or "" for one of builtInProjects, which it builds. The caller
// holds s.mu.
func (s *Server) findProject(keyOrID string) (string, map[string]any, bool) {
	if id, key, found := lookup(builtInProjects, keyOrID); found {
		return "", map[string]any{
			"key": key, "id": id, "organization_id": OrganizationID, "name": key,
			"created_at": timestamp, "updated_at": timestamp,
		}, true
	}
	project, found := s.find(projectCollection, keyOrID)
	if !found {
		return "", nil, false
	}
	return str(project, "key"), project, true
}

// projectIDKey returns the ID and key of the project whose key or ID is keyOrID.
// The caller holds s.mu.
func (s *Server) projectIDKey(keyOrID string) (id, key string, found bool) {
	_, project, found := s.findProject(keyOrID)
	return str(project, "id"), str(project, "key"), found
}
