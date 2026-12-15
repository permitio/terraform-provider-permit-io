package mockpermit

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	groupMemberCollection = "group_members"
	groupUsersPattern     = "/v2/schema/{proj_id}/{env_id}/groups/{group_instance_key}/users"
	groupUserPattern      = groupUsersPattern + "/{user_id}"
)

// GroupMembers serves the group member requests that permitio_group_member sends
// itself through apiclient: add a user to a group, remove the user, and list the
// group's users a page at a time. The group must have been created through Groups
// or added with AddGroup, and the user through Users. A path names the group as
// findGroup does and the user by key or ID. The body's tenant is required, and the
// API ignores it: a member holds the member role of the group's resource type in
// the group's tenant. Adding a user who is already a member and removing one who
// is not both succeed, as in the API. The fake stores a member under the group's
// stored key and the user's key, with the user's key and ID, which the list
// returns. The users of a group's parent groups, which the API makes members of
// the group, are not listed: the list holds direct members only, which
// TestAccGroupMembership checks against the API. The fake fails the test on a
// request for a user that does not exist, which the API may create.
var GroupMembers = Routes{
	{"PUT " + groupUserPattern, "groups.addMember (HTTP)", (*Server).addGroupMember},
	{"DELETE " + groupUserPattern, "groups.removeMember (HTTP)", (*Server).removeGroupMember},
	{"GET " + groupUsersPattern, "groups.hasMember (HTTP)", (*Server).listGroupMembers},
}

func (s *Server) addGroupMember(w http.ResponseWriter, r *http.Request) {
	s.withGroupMember(w, r, func(group map[string]any, storedKey string, user map[string]any) {
		members := s.collection(groupMemberCollection)
		if _, exists := members[storedKey]; !exists {
			members[storedKey] = map[string]any{"id": user["id"], "key": user["key"]}
		}
		s.writeJSON(w, http.StatusOK, groupAnswer(group))
	})
}

func (s *Server) removeGroupMember(w http.ResponseWriter, r *http.Request) {
	s.withGroupMember(w, r, func(_ map[string]any, storedKey string, _ map[string]any) {
		delete(s.collection(groupMemberCollection), storedKey)
		w.WriteHeader(http.StatusNoContent)
	})
}

// withGroupMember reads a GroupAssignUser body and resolves the group and the user
// in the path. It then calls do, holding s.mu, with the group, the key the fake
// stores the membership under and the user. It writes an error instead when the body is not a
// GroupAssignUser or the group does not exist, and fails the test when the user
// does not exist; see GroupMembers.
func (s *Server) withGroupMember(w http.ResponseWriter, r *http.Request,
	do func(group map[string]any, storedKey string, user map[string]any),
) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "tenant") {
		return
	}
	if str(body, "tenant") == "" {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"tenant is required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	groupKey, group, ok := s.findGroup(r.PathValue("group_instance_key"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "group not found")
		return
	}
	user, ok := s.find(userCollection, r.PathValue("user_id"))
	if !ok {
		s.refuseUnconfirmed(w, r, "the user does not exist")
		return
	}
	do(group, childKey(groupKey, str(user, "key")), user)
}

// groupAnswer returns group as the API answers a change to its members or its
// children, a GroupRead, without the roles and users it may list.
func groupAnswer(group map[string]any) map[string]any {
	return map[string]any{
		"group_instance_key":      group["group_instance_key"],
		"group_resource_type_key": group["group_resource_type_key"],
		"group_tenant":            group["group_tenant"],
	}
}

// listGroupMembers returns a page of the users of the group in the path, in the
// order they were created, with the total count.
func (s *Server) listGroupMembers(w http.ResponseWriter, r *http.Request) {
	page, ok := s.listQuery(w, r, 100)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	groupKey, _, ok := s.findGroup(r.PathValue("group_instance_key"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "group not found")
		return
	}
	users := []map[string]any{}
	for storedKey, member := range s.collection(groupMemberCollection) {
		if strings.HasPrefix(storedKey, childKey(groupKey, "")) {
			users = append(users, maps.Clone(member))
		}
	}
	slices.SortFunc(users, byID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"data":        page.of(users),
		"total_count": len(users),
		"page_count":  page.count(users),
	})
}
