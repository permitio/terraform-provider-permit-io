package mockpermit

import (
	"maps"
	"net/http"
	"regexp"
	"strings"
)

const (
	userCollection = "users"
	usersPattern   = "/v2/facts/{proj_id}/{env_id}/users"
	userPattern    = usersPattern + "/{user_id}"
)

// userKeyForm is the spec's pattern for the key of a user.
var userKeyForm = regexp.MustCompile(`^[A-Za-z0-9|@+\-._]+$`)

// emailDisplayNameForm matches an email written with a display name, such as
// "Jane Doe <jane@example.com>", and captures the address.
var emailDisplayNameForm = regexp.MustCompile(`^[^<>]*<([^<>]*)>\s*$`)

// Users serves the user operations that the permitio_user data source calls
// through the SDK, get by key or ID, and that the permitio_user resource sends
// through apiclient: create, and get, update and delete by key or ID. The data
// source's and the resource's get are one request, so they share a route. A user
// without attributes has the spec's default of none. A PATCH overwrites each field
// it has, an explicit null included, and replaces the attributes whole, as the API
// replaces a tenant's. Like the API, it stores an email without a display name or
// the spaces around the address, and with the domain in lowercase. Deleting a user
// deletes its role assignments and its group memberships, as the API does. The
// fake leaves the user's roles and tenants out of the user it returns, since the
// provider never reads them, and fails the test on a create that sets
// role_assignments, which it does not model, and on null attributes, whose effect
// is unconfirmed.
var Users = Routes{
	{"GET " + userPattern, "Users.Get", (*Server).getUser},
	{"POST " + usersPattern, "users.create (HTTP)", (*Server).createUser},
	{"GET " + userPattern, "users.read (HTTP)", (*Server).getUser},
	{"PATCH " + userPattern, "users.update (HTTP)", (*Server).updateUser},
	{"DELETE " + userPattern, "users.delete (HTTP)", (*Server).deleteUser},
}

// AddUser stores a user the way the API creates one from body, a UserCreate JSON
// object, and returns the user's ID. A test whose configuration has no
// permitio_user for a user it refers to, such as a test of the user data source or
// of a role assignment, adds the user this way, and after destroy checks with
// CheckStored that only its users are left. AddUser fails the test on a body the
// API would reject, and on one the fake does not model; see Users.
func (s *Server) AddUser(body string) string {
	s.t.Helper()
	return str(s.serveSeed((*Server).createUser, nil, body), "id")
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "key", "email", "first_name", "last_name",
		"attributes", "role_assignments") ||
		!s.unmodelledFieldsUnset(w, r, body, "role_assignments") ||
		!s.userFieldsValid(w, r, body) {
		return
	}
	key := str(body, "key")
	if !userKeyForm.MatchString(key) {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key is required and holds only letters, digits, |, @, +, -, . and _")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	users := s.collection(userCollection)
	if _, exists := users[key]; exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY", "user "+key+" already exists")
		return
	}
	user := s.newObject()
	user["attributes"] = map[string]any{}
	storeEmail(body)
	maps.Copy(user, body)
	users[key] = user
	s.writeJSON(w, http.StatusOK, user)
}

func (s *Server) getUser(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.find(userCollection, r.PathValue("user_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
		return
	}
	s.writeJSON(w, http.StatusOK, user)
}

// updateUser overwrites each field the body has; see Users.
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "email", "first_name", "last_name", "attributes") ||
		!s.userFieldsValid(w, r, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.find(userCollection, r.PathValue("user_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
		return
	}
	storeEmail(body)
	maps.Copy(user, body)
	s.writeJSON(w, http.StatusOK, user)
}

// deleteUser deletes the user and its role assignments; see Users.
func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.find(userCollection, r.PathValue("user_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
		return
	}
	maps.DeleteFunc(s.collection(roleAssignmentCollection),
		func(_ string, assignment map[string]any) bool {
			return assignment["user_id"] == user["id"]
		})
	maps.DeleteFunc(s.collection(groupMemberCollection),
		func(_ string, member map[string]any) bool {
			return member["id"] == user["id"]
		})
	delete(s.collection(userCollection), str(user, "key"))
	w.WriteHeader(http.StatusNoContent)
}

// userFieldsValid answers 422 and returns false when a field of a user body has a
// type its request model does not allow: an email, first_name or last_name that is
// neither a string nor null, or attributes that are neither an object nor null.
// Null attributes fail the test; see Users.
func (s *Server) userFieldsValid(w http.ResponseWriter, r *http.Request,
	body map[string]any,
) bool {
	var problems []string
	for _, field := range []string{"email", "first_name", "last_name"} {
		if value := body[field]; value != nil {
			if _, ok := value.(string); !ok {
				problems = append(problems, field+" is neither a string nor null")
			}
		}
	}
	attributes, given := body["attributes"]
	if given && attributes == nil {
		s.refuseUnconfirmed(w, r, "the body sets attributes to null")
		return false
	}
	if _, ok := attributes.(map[string]any); given && !ok {
		problems = append(problems, "attributes is neither an object nor null")
	}
	if len(problems) == 0 {
		return true
	}
	s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
		strings.Join(problems, "; "))
	return false
}

// storeEmail sets the email of a valid user body to the form the API stores it in;
// see Users.
func storeEmail(body map[string]any) {
	email, ok := body["email"].(string)
	if !ok {
		return
	}
	if match := emailDisplayNameForm.FindStringSubmatch(email); match != nil {
		email = match[1]
	}
	email = strings.TrimSpace(email)
	if at := strings.LastIndex(email, "@"); at >= 0 {
		email = email[:at] + strings.ToLower(email[at:])
	}
	body["email"] = email
}
