package mockpermit

import "net/http"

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
// project by key or ID, ProjectID or OtherProjectID, and an environment of
// ProjectID by key or ID, EnvironmentID or OtherEnvironmentID. OtherProjectID has
// no environments.
var ScopeLookups = Routes{
	{"GET " + projectPattern, scopePackage + ".readProject (HTTP)", (*Server).getProject},
	{
		"GET " + environmentPattern, scopePackage + ".readEnvironment (HTTP)",
		(*Server).getEnvironment,
	},
}

// projects are the projects the fake reads, by ID, with their keys.
var projects = map[string]string{ProjectID: ProjectKey, OtherProjectID: OtherProjectKey}

// environments are the environments of ProjectID the fake reads, by ID, with their
// keys.
var environments = map[string]string{
	EnvironmentID: EnvironmentKey, OtherEnvironmentID: OtherEnvironmentKey,
}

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

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id, key, found := lookup(projects, r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"key": key, "id": id, "organization_id": OrganizationID, "name": key,
		"created_at": timestamp, "updated_at": timestamp,
	})
}

func (s *Server) getEnvironment(w http.ResponseWriter, r *http.Request) {
	projectID, _, found := lookup(projects, r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return
	}
	id, key, found := lookup(environments, r.PathValue("environment"))
	if !found || projectID != ProjectID {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "environment not found")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"key": key, "id": id, "organization_id": OrganizationID, "project_id": ProjectID,
		"name": key, "created_at": timestamp, "updated_at": timestamp,
	})
}
