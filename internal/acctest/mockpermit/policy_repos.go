package mockpermit

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	policyRepoCollection = "policy_repos"
	policyRepoPattern    = projectPattern + "/repos/{repo}"
	// activeField marks the stored policy repository that is the active one of its
	// project. The fake keeps it on the stored object, so that SetStored can
	// activate a repository the way a change outside Terraform would, and leaves it
	// out of every answer, as the API's repository has no such field.
	activeField = "active"
	// maskedPrivateKey is what the fake answers in place of a repository's private
	// key, as the API masks it.
	maskedPrivateKey = "********"
)

// PolicyRepos serves the policy repository operations that permitio_policy_repo
// sends through apiclient: create in a project, get and delete by key or ID, and
// get the project's active repository. The project in a path is ProjectID,
// OtherProjectID or one that Projects created, by key or ID; any other is a 404.
// The fake stores a repository under "project key:repository key", answers 409 on
// a key that a repository of the project already has, and answers each repository
// with its private key masked. A new repository is pending until
// ValidatePolicyRepos validates it. The active repository's route answers 404
// when the project has none, which the provider takes as no active repository;
// the spec documents no answer for that case. The fake does not model the key
// level the API needs, cloning the repository, or the activate and disable
// routes, which the provider does not send. It also reads a project by key or ID,
// as ScopeLookups does, with which permitio_policy_repo tells a project that does
// not exist from one the repository is not in.
var PolicyRepos = Routes{
	{
		"POST " + projectPattern + "/repos", "policy_repos.create (HTTP)",
		(*Server).createPolicyRepo,
	},
	{
		"GET " + projectPattern + "/repos/active", "policy_repos.readActive (HTTP)",
		(*Server).getActivePolicyRepo,
	},
	{"GET " + policyRepoPattern, "policy_repos.read (HTTP)", (*Server).getPolicyRepo},
	{"DELETE " + policyRepoPattern, "policy_repos.delete (HTTP)", (*Server).deletePolicyRepo},
	{"GET " + projectPattern, "policy_repos.readProject (HTTP)", (*Server).getProject},
}

// policyRepoFields are the fields of a create body, and credentialFields those of
// its credentials.
var (
	policyRepoFields = []string{
		"key", "url", "main_branch_name", "credentials", "activate_when_validated",
	}
	credentialFields = []string{"auth_type", "username", "private_key", "public_key"}
)

// ValidatePolicyRepos does what the API does some time after a repository is
// created: it validates every pending repository, and makes the last one created
// with activate_when_validated the active repository of its project.
func (s *Server) ValidatePolicyRepos() {
	s.mu.Lock()
	defer s.mu.Unlock()
	repos := s.collection(policyRepoCollection)
	for _, storedKey := range slices.SortedFunc(maps.Keys(repos), func(a, b string) int {
		return byID(repos[a], repos[b])
	}) {
		repo := repos[storedKey]
		if repo["status"] != "pending" {
			continue
		}
		repo["status"] = "valid"
		if repo["activate_when_validated"] != true {
			continue
		}
		project, _, _ := strings.Cut(storedKey, ":")
		for otherKey, other := range repos {
			if strings.HasPrefix(otherKey, childKey(project, "")) {
				delete(other, activeField)
			}
		}
		repo[activeField] = true
	}
}

func (s *Server) createPolicyRepo(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, policyRepoFields...) ||
		!s.policyRepoFieldsValid(w, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, projectKey, found := s.projectIDKey(r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return
	}
	key := str(body, "key")
	if _, _, exists := s.findChild(policyRepoCollection, projectKey, key); exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
			"policy repository "+key+" already exists")
		return
	}
	// policyRepoFieldsValid checked that the body has credentials.
	given, _ := body["credentials"].(map[string]any)
	credentials := map[string]any{"auth_type": "ssh", "public_key": nil}
	maps.Copy(credentials, given)
	repo := map[string]any{
		"id": s.newID(), "status": "pending", "main_branch_name": "main",
		"activate_when_validated": false,
	}
	maps.Copy(repo, body)
	repo["credentials"] = credentials
	s.collection(policyRepoCollection)[childKey(projectKey, key)] = repo
	s.writeJSON(w, http.StatusOK, policyRepoAnswer(repo))
}

func (s *Server) getPolicyRepo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, repo, ok := s.pathPolicyRepo(w, r)
	if !ok {
		return
	}
	s.writeJSON(w, http.StatusOK, policyRepoAnswer(repo))
}

// getActivePolicyRepo answers the active repository of the project, or 404 when
// it has none; see PolicyRepos.
func (s *Server) getActivePolicyRepo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, projectKey, found := s.projectIDKey(r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return
	}
	for storedKey, repo := range s.collection(policyRepoCollection) {
		if strings.HasPrefix(storedKey, childKey(projectKey, "")) && repo[activeField] == true {
			s.writeJSON(w, http.StatusOK, policyRepoAnswer(repo))
			return
		}
	}
	s.writeError(w, http.StatusNotFound, "NOT_FOUND", "the project has no active policy repository")
}

// deletePolicyRepo deletes the repository, the active one of its project too.
func (s *Server) deletePolicyRepo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	storedKey, _, ok := s.pathPolicyRepo(w, r)
	if !ok {
		return
	}
	delete(s.collection(policyRepoCollection), storedKey)
	w.WriteHeader(http.StatusNoContent)
}

// policyRepoFieldsValid answers 422 and returns false when the body has no key
// that apiKeyForm matches, no url string, credentials that are not an object with
// a username and a private key, or a field of the wrong type.
func (s *Server) policyRepoFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	invalid := func(message string) bool {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", message)
		return false
	}
	if !apiKeyForm.MatchString(str(body, "key")) {
		return invalid("key is required and holds only letters, digits, - and _")
	}
	if _, ok := body["url"].(string); !ok {
		return invalid("url is required and is a string")
	}
	if branch, given := body["main_branch_name"]; given {
		if _, ok := branch.(string); !ok {
			return invalid("main_branch_name is not a string")
		}
	}
	if activate, given := body["activate_when_validated"]; given {
		if _, ok := activate.(bool); !ok {
			return invalid("activate_when_validated is not a boolean")
		}
	}
	credentials, ok := body["credentials"].(map[string]any)
	if !ok {
		return invalid("credentials is required and is an object")
	}
	if !s.knownFieldsOnly(w, credentials, credentialFields...) {
		return false
	}
	for _, field := range []string{"username", "private_key"} {
		if _, ok := credentials[field].(string); !ok {
			return invalid("credentials." + field + " is required and is a string")
		}
	}
	if authType, given := credentials["auth_type"]; given && authType != "ssh" {
		return invalid("credentials.auth_type is not ssh")
	}
	switch credentials["public_key"].(type) {
	case nil, string:
	default:
		return invalid("credentials.public_key is neither a string nor null")
	}
	return true
}

// pathPolicyRepo returns the repository that the path names and the key it is
// stored under. It answers 404 when the path names no project or repository the
// fake knows. The caller holds s.mu.
func (s *Server) pathPolicyRepo(w http.ResponseWriter, r *http.Request) (
	string, map[string]any, bool,
) {
	_, projectKey, found := s.projectIDKey(r.PathValue("project"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "project not found")
		return "", nil, false
	}
	storedKey, repo, found := s.findChild(policyRepoCollection, projectKey, r.PathValue("repo"))
	if !found {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "policy repository not found")
		return "", nil, false
	}
	return storedKey, repo, true
}

// policyRepoAnswer returns repo as the API answers it: without activeField, and
// with its private key masked.
func policyRepoAnswer(repo map[string]any) map[string]any {
	answer := maps.Clone(repo)
	delete(answer, activeField)
	if credentials, ok := repo["credentials"].(map[string]any); ok {
		masked := maps.Clone(credentials)
		masked["private_key"] = maskedPrivateKey
		answer["credentials"] = masked
	}
	return answer
}
