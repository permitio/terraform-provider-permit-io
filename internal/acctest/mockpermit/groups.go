package mockpermit

import (
	"maps"
	"net/http"
	"strings"
)

const (
	// defaultGroupType is the resource type of a group whose create body names
	// none, the spec's default.
	defaultGroupType = "group"
	// groupMemberRole is the role of a group's resource type that the group's
	// members hold.
	groupMemberRole = "member"
	// groupMemberRoleName is the name the API gives the member role it adds.
	groupMemberRoleName = "Member"
)

// Groups serves the group requests that permitio_group sends itself through
// apiclient: create a group, read it, which GroupRoles serves too, and delete it;
// and read a tenant, which permitio_group does to turn the tenant the API gives
// into its key. A create body names the tenant and the resource type by key, and
// the tenant must exist. A group is a resource instance of its type, whose members
// hold the type's member role, and the fake stores it under "type:key", so that
// groups of different types can share a key. A path names a group as "type:key",
// by its ID, or by its key alone, which the API takes as a group of the type group.
// The API creates the type when it is missing; the fake does not model the type it
// creates, so it fails the test on a create whose type does not exist. It adds the
// type's member role, with no permissions, when the type has none, and deletes the
// role with the last resource instance of the type. It answers 409 on a key that a
// group or a resource instance of the type already has. A delete also removes the
// group's members and its links to other groups, as the API does (see GroupMembers
// and GroupNesting); it fails the test on the delete of a group that still has
// roles, since what the API does with them is unconfirmed. The patterns are written out whole.
var Groups = Routes{
	{
		"POST /v2/schema/{proj_id}/{env_id}/groups",
		"groups.create (HTTP)", (*Server).createGroup,
	},
	{
		"GET /v2/schema/{proj_id}/{env_id}/groups/direct/{group_instance_key}",
		"groups.read (HTTP)", (*Server).getDirectGroup,
	},
	{
		"DELETE /v2/schema/{proj_id}/{env_id}/groups/{group_instance_key}",
		"groups.delete (HTTP)", (*Server).deleteGroup,
	},
	{
		"GET /v2/facts/{proj_id}/{env_id}/tenants/{tenant_id}",
		"groups.tenantKey (HTTP)", (*Server).getTenant,
	},
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "group_instance_key", "group_tenant",
		"group_resource_type_key") {
		return
	}
	key, tenantKey := str(body, "group_instance_key"), str(body, "group_tenant")
	if key == "" || tenantKey == "" {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"group_instance_key and group_tenant are required")
		return
	}
	typeKey := str(body, "group_resource_type_key")
	if typeKey == "" {
		typeKey = defaultGroupType
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tenant, ok := s.findKey(w, r, tenantCollection, tenantKey, "tenant")
	if !ok {
		return
	}
	resource, exists := s.collection(resourceCollection)[typeKey]
	if !exists {
		s.refuseUnconfirmed(w, r, "the group's resource type "+typeKey+
			" does not exist, which the API creates")
		return
	}
	groups, storedKey := s.collection(groupCollection), childKey(typeKey, key)
	_, isInstance := s.collection(resourceInstanceCollection)[storedKey]
	if _, isGroup := groups[storedKey]; isGroup || isInstance {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
			"resource instance "+storedKey+" already exists")
		return
	}
	roles := s.collection(resourceRoleCollection)
	if _, exists := roles[childKey(typeKey, groupMemberRole)]; !exists {
		role := s.newObject()
		maps.Copy(role, map[string]any{
			"key": groupMemberRole, "name": groupMemberRoleName, "permissions": []any{},
			"extends": []any{}, "resource_id": resource["id"], "resource": typeKey,
		})
		roles[childKey(typeKey, groupMemberRole)] = role
	}
	groups[storedKey] = map[string]any{
		"id": s.newID(), "group_resource_type_key": typeKey, "group_instance_key": key,
		"group_tenant": tenant["key"],
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"group_resource_type_key": typeKey, "group_instance_key": key,
		"group_tenant": tenant["key"], "assigned_roles": []string{}, "users": []string{},
	})
}

// deleteGroup deletes the group in the path, and its type's member role when no
// other resource instance of the type is left.
func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	storedKey, group, ok := s.findGroup(r.PathValue("group_instance_key"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "group not found")
		return
	}
	for roleKey := range s.collection(groupRoleCollection) {
		if strings.HasPrefix(roleKey, storedKey+":") {
			s.refuseUnconfirmed(w, r, "the group still has roles")
			return
		}
	}
	s.deleteGroupData(storedKey, group)
	w.WriteHeader(http.StatusNoContent)
}

// deleteGroupData deletes group, stored under storedKey, with its members and its
// links to other groups, and its type's member role when no other resource
// instance of the type is left, as the API does. The caller holds s.mu.
func (s *Server) deleteGroupData(storedKey string, group map[string]any) {
	delete(s.collection(groupCollection), storedKey)
	maps.DeleteFunc(s.collection(groupMemberCollection),
		func(memberKey string, _ map[string]any) bool {
			return strings.HasPrefix(memberKey, childKey(storedKey, ""))
		})
	maps.DeleteFunc(s.collection(groupLinkCollection),
		func(_ string, link map[string]any) bool {
			return link["parent"] == storedKey || link["child"] == storedKey
		})
	typeKey := str(group, "group_resource_type_key")
	if !s.hasInstances(typeKey) {
		delete(s.collection(resourceRoleCollection), childKey(typeKey, groupMemberRole))
	}
}

// hasInstances reports whether a group or another resource instance of the
// resource with key typeKey is stored. The caller holds s.mu.
func (s *Server) hasInstances(typeKey string) bool {
	for _, collection := range []string{groupCollection, resourceInstanceCollection} {
		for storedKey := range s.collection(collection) {
			if strings.HasPrefix(storedKey, childKey(typeKey, "")) {
				return true
			}
		}
	}
	return false
}

// findGroup returns the group that ident names in a path, and the key it is stored
// under: "type:key" names a group of that type, an ID names the group with that ID,
// and a key alone names a group of the type group, as in the API. The caller holds
// s.mu.
func (s *Server) findGroup(ident string) (string, map[string]any, bool) {
	groups := s.collection(groupCollection)
	if !strings.Contains(ident, ":") {
		for storedKey, group := range groups {
			if sameID(group["id"], ident) {
				return storedKey, group, true
			}
		}
		ident = childKey(defaultGroupType, ident)
	}
	group, ok := groups[ident]
	return ident, group, ok
}
