package mockpermit

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	roleCollection         = "roles"
	rolesPattern           = "/v2/schema/{proj_id}/{env_id}/roles"
	rolePattern            = rolesPattern + "/{role_id}"
	resourceRoleCollection = "resource_roles"
	resourceRolesPattern   = resourcePattern + "/roles"
	resourceRolePattern    = resourceRolesPattern + "/{role_id}"
)

// Roles serves the top-level role operations permitio_role calls: create; get,
// update and delete by key or ID; and assign and remove permissions. A top-level
// role's permissions name actions and action groups as resource:key, and the roles
// it extends are top-level roles; see checkPermissions and checkExtends. A role's
// attributes are an object or null, and an update that nulls them clears them.
// The patterns of every route but the delete are written out whole: the provider
// package roles sends those requests itself, through apiclient.
var Roles = Routes{
	{"POST /v2/schema/{proj_id}/{env_id}/roles", "roles.createRole (HTTP)", (*Server).createRole},
	{
		"GET /v2/schema/{proj_id}/{env_id}/roles/{role_id}",
		"roles.readRole (HTTP)", (*Server).getRole,
	},
	{
		"PATCH /v2/schema/{proj_id}/{env_id}/roles/{role_id}",
		"roles.updateRole (HTTP)", (*Server).updateRole,
	},
	{"DELETE " + rolePattern, "Roles.Delete", (*Server).deleteRole},
	{
		"POST /v2/schema/{proj_id}/{env_id}/roles/{role_id}/permissions",
		"roles.assignRolePermissions (HTTP)", (*Server).assignPermissions,
	},
	{
		"DELETE /v2/schema/{proj_id}/{env_id}/roles/{role_id}/permissions",
		"roles.removeRolePermissions (HTTP)", (*Server).removePermissions,
	},
}

// ResourceRoles serves the same operations as Roles for the roles of a resource,
// which permitio_role manages when its resource is set. A resource role's
// permissions name the resource's actions and action groups by key, and list the
// groups after the actions; see ResourceActionGroups. The roles it extends are roles of
// the same resource. Its granted_to is null until a derivation first grants it, and
// from then on lists the derivations that grant it and the conditions they apply
// under; see ImplicitGrants and RoleDerivationConditions. Deleting a resource role
// deletes the derivations that grant it and those from it, as the API does. The
// patterns of the routes the provider package roles sends itself, through
// apiclient, are written out whole; permitio_role_derivation reads a resource role
// with ResourceRoles.Get.
var ResourceRoles = Routes{
	{
		"POST /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/roles",
		"roles.createResourceRole (HTTP)", (*Server).createRole,
	},
	{"GET " + resourceRolePattern, "ResourceRoles.Get", (*Server).getRole},
	{
		"GET /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/roles/{role_id}",
		"roles.readResourceRole (HTTP)", (*Server).getRole,
	},
	{
		"PATCH /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/roles/{role_id}",
		"roles.updateResourceRole (HTTP)", (*Server).updateRole,
	},
	{"DELETE " + resourceRolePattern, "ResourceRoles.Delete", (*Server).deleteRole},
	{
		"POST /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/roles/{role_id}/permissions",
		"roles.assignResourceRolePermissions (HTTP)", (*Server).assignPermissions,
	},
	{
		"DELETE /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/roles/{role_id}/permissions",
		"roles.removeResourceRolePermissions (HTTP)", (*Server).removePermissions,
	},
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, roleModelFields(r, true)...) ||
		!s.unmodelledFieldsUnset(w, r, body, "granted_to", "v1compat_is_built_in") ||
		!s.objectOrNullIfGiven(w, body, "attributes") {
		return
	}
	key := str(body, "key")
	if !apiKeyForm.MatchString(key) || str(body, "name") == "" {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key and name are required, and key holds only letters, digits, - and _")
		return
	}
	permissions, extends, ok := s.roleReferences(w, body)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.roleParent(w, r)
	if !ok {
		return
	}
	if _, _, exists := s.findRole(resource, key); exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY", "role "+key+" already exists")
		return
	}
	if !s.checkPermissions(w, r, resource, permissions, false) ||
		!s.checkExtends(w, r, resource, key, extends) {
		return
	}
	role := s.newObject()
	role["permissions"] = []any{}
	role["extends"] = []any{}
	maps.Copy(role, body)
	if resource == nil {
		s.collection(roleCollection)[key] = role
	} else {
		role["resource_id"] = resource["id"]
		role["resource"] = resource["key"]
		s.collection(resourceRoleCollection)[childKey(str(resource, "key"), key)] = role
	}
	s.writeJSON(w, http.StatusOK, s.roleRead(resource, role))
}

func (s *Server) getRole(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if resource, _, role, ok := s.pathRole(w, r); ok {
		s.writeJSON(w, http.StatusOK, s.roleRead(resource, role))
	}
}

func (s *Server) updateRole(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, roleModelFields(r, false)...) ||
		!s.unmodelledFieldsUnset(w, r, body, "granted_to") ||
		!s.objectOrNullIfGiven(w, body, "attributes") {
		return
	}
	permissions, extends, ok := s.roleReferences(w, body)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, _, role, ok := s.pathRole(w, r)
	if !ok || !s.checkPermissions(w, r, resource, permissions, false) ||
		!s.checkExtends(w, r, resource, str(role, "key"), extends) {
		return
	}
	maps.Copy(role, body)
	s.writeJSON(w, http.StatusOK, s.roleRead(resource, role))
}

func (s *Server) deleteRole(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, storedKey, _, ok := s.pathRole(w, r)
	if !ok {
		return
	}
	if resource == nil {
		delete(s.collection(roleCollection), storedKey)
	} else {
		s.deleteResourceRole(storedKey)
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteResourceRole deletes the resource role stored under storedKey, with the
// derivations that grant it and those from it, as the API does. The caller holds
// s.mu.
func (s *Server) deleteResourceRole(storedKey string) {
	role := s.collection(resourceRoleCollection)[storedKey]
	resourceKey, roleKey := str(role, "resource"), str(role, "key")
	maps.DeleteFunc(s.collection(implicitGrantCollection),
		func(_ string, grant map[string]any) bool {
			rule, _ := grant["rule"].(map[string]any)
			return grant["resource"] == resourceKey && grant["to_role"] == roleKey ||
				rule["on_resource"] == resourceKey && rule["role"] == roleKey
		})
	delete(s.collection(resourceRoleCollection), storedKey)
}

// assignPermissions adds the permissions in the body that the role does not have
// yet, as the API does.
func (s *Server) assignPermissions(w http.ResponseWriter, r *http.Request) {
	s.changePermissions(w, r, false, func(current []any, permissions []string) []any {
		for _, permission := range permissions {
			if !slices.Contains(current, any(permission)) {
				current = append(current, permission)
			}
		}
		return current
	})
}

// removePermissions removes the permissions in the body from the role, skipping
// any it does not have, as the API does.
func (s *Server) removePermissions(w http.ResponseWriter, r *http.Request) {
	s.changePermissions(w, r, true, func(current []any, permissions []string) []any {
		return slices.DeleteFunc(current, func(permission any) bool {
			name, _ := permission.(string)
			return slices.Contains(permissions, name)
		})
	})
}

// changePermissions applies change to the role's permissions and the ones in the
// body, once checkPermissions has checked them.
func (s *Server) changePermissions(w http.ResponseWriter, r *http.Request, removing bool,
	change func(current []any, permissions []string) []any,
) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "permissions") {
		return
	}
	permissions, ok := stringList(body["permissions"])
	if !ok {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"permissions must be a list of strings")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, _, role, ok := s.pathRole(w, r)
	if !ok || !s.checkPermissions(w, r, resource, permissions, removing) {
		return
	}
	current, _ := role["permissions"].([]any)
	role["permissions"] = change(slices.Clone(current), permissions)
	s.writeJSON(w, http.StatusOK, s.roleRead(resource, role))
}

// roleModelFields returns the fields of the API's request model for a create of
// the role the request path names, or for an update when create is false:
// RoleCreate or RoleUpdate for a top-level role, ResourceRoleCreate or
// ResourceRoleUpdate for a role of a resource. The fake fails the test on
// granted_to, which creates derivations it does not model, and on
// v1compat_is_built_in, which the API does not return.
func roleModelFields(r *http.Request, create bool) []string {
	topLevel := r.PathValue("resource_id") == ""
	fields := []string{"name", "description", "permissions", "attributes", "extends", "granted_to"}
	if create {
		fields = append(fields, "key")
	}
	if create || topLevel {
		fields = append(fields, "v1compat_attributes", "v1compat_settings")
	}
	if create && topLevel {
		fields = append(fields, "v1compat_is_built_in")
	}
	return fields
}

// roleReferences returns the permissions and extends of a role body, each nil when
// the body leaves it out. It answers 422 and returns false when one is not a list
// of strings.
func (s *Server) roleReferences(w http.ResponseWriter, body map[string]any) (
	permissions, extends []string, ok bool,
) {
	var lists [2][]string
	for i, field := range []string{"permissions", "extends"} {
		value, given := body[field]
		if !given {
			continue
		}
		if lists[i], ok = stringList(value); !ok {
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				field+" must be a list of strings")
			return nil, nil, false
		}
	}
	return lists[0], lists[1], true
}

// checkPermissions answers 422 and returns false when a permission of a role of
// resource, or of a top-level role when resource is nil, names no action or action
// group, and fails the test and returns false when what the API does with one is
// unconfirmed; see permissionProblem. When removing, it fails the test on a
// permission that names nothing too: the API skips a permission the role does not
// have, but whether it checks the permission first is unconfirmed. The caller
// holds s.mu.
func (s *Server) checkPermissions(w http.ResponseWriter, r *http.Request,
	resource map[string]any, permissions []string, removing bool,
) bool {
	for _, permission := range permissions {
		problem, unconfirmed := s.permissionProblem(resource, permission)
		switch {
		case problem == "":
			continue
		case unconfirmed || removing:
			s.refuseUnconfirmed(w, r, "the body has the permission "+permission+", which "+
				problem)
		default:
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				"the permission "+permission+" "+problem)
		}
		return false
	}
	return true
}

// permissionProblem says what is wrong with a permission of a role of resource, or
// of a top-level role when resource is nil, and whether what the API does with it
// is unconfirmed. It returns "" for a permission that names an action or action
// group of the resource: by key on a role of a resource, and as resource:key on a
// top-level role. The caller holds s.mu.
func (s *Server) permissionProblem(resource map[string]any, permission string) (
	problem string, unconfirmed bool,
) {
	resourceKey, key, qualified := strings.Cut(permission, ":")
	switch {
	case resource != nil && qualified:
		return "is written resource:key on a role of a resource", true
	case resource == nil && !qualified:
		return "is not written resource:key on a top-level role", true
	case resource == nil:
		var exists bool
		if resource, exists = s.collection(resourceCollection)[resourceKey]; !exists {
			if s.exists(resourceCollection, resourceKey) {
				return "names its resource by ID", true
			}
			return "names no resource", false
		}
	default:
		key = permission
	}
	actions, _ := resource["actions"].(blocks)
	_, isAction := actions[key]
	_, isGroup := s.actionGroupsOf(str(resource, "key"))[key]
	if isAction || isGroup {
		return "", false
	}
	for _, action := range actions {
		if sameID(action["id"], key) {
			return "names its action by ID", true
		}
	}
	return "names no action or action group of the resource " + str(resource, "key"), false
}

// checkExtends answers 422 and returns false when a role in extends is not a role
// of resource, or a top-level role when resource is nil. It fails the test and
// returns false on a role named by ID, or one that is or extends the role with key
// roleKey, since what the API does with them is unconfirmed. The caller holds s.mu.
func (s *Server) checkExtends(w http.ResponseWriter, r *http.Request,
	resource map[string]any, roleKey string, extends []string,
) bool {
	for _, key := range extends {
		_, extended, exists := s.findRole(resource, key)
		switch {
		case !exists:
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				"extends names the role "+key+", which is not a role of the same resource or "+
					"a top-level role like the one it extends")
		case str(extended, "key") != key:
			s.refuseUnconfirmed(w, r, "the body names the role "+key+" in extends by ID")
		case s.extendsRole(resource, extended, roleKey, map[string]bool{}):
			s.refuseUnconfirmed(w, r, "extends makes the role "+roleKey+" extend itself")
		default:
			continue
		}
		return false
	}
	return true
}

// extendsRole reports whether role is the role with key target or extends it,
// directly or through other roles of resource. seen holds the keys of the roles
// checked already. The caller holds s.mu.
func (s *Server) extendsRole(resource, role map[string]any, target string,
	seen map[string]bool,
) bool {
	key := str(role, "key")
	if key == target {
		return true
	}
	if seen[key] {
		return false
	}
	seen[key] = true
	extends, _ := stringList(role["extends"])
	for _, next := range extends {
		_, nextRole, exists := s.findRole(resource, next)
		if exists && s.extendsRole(resource, nextRole, target, seen) {
			return true
		}
	}
	return false
}

// roleParent returns the resource whose roles the request is about, or nil for a
// request about top-level roles. It writes a 404 and returns false when the
// resource does not exist. The caller holds s.mu.
func (s *Server) roleParent(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	if r.PathValue("resource_id") == "" {
		return nil, true
	}
	return s.pathResource(w, r)
}

// pathRole returns the role the request path names, its resource (nil for a
// top-level role) and the key it is stored under, or writes a 404 and returns
// false. The caller holds s.mu.
func (s *Server) pathRole(w http.ResponseWriter, r *http.Request) (
	resource map[string]any, storedKey string, role map[string]any, ok bool,
) {
	resource, ok = s.roleParent(w, r)
	if !ok {
		return nil, "", nil, false
	}
	storedKey, role, ok = s.findRole(resource, r.PathValue("role_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "role not found")
	}
	return resource, storedKey, role, ok
}

// findRole returns the role with this key or ID among the top-level roles, or
// among the roles of resource when it is not nil, and the key it is stored under.
// The caller holds s.mu.
func (s *Server) findRole(resource map[string]any, keyOrID string) (string, map[string]any, bool) {
	if resource == nil {
		role, ok := s.find(roleCollection, keyOrID)
		return str(role, "key"), role, ok
	}
	return s.findChild(resourceRoleCollection, str(resource, "key"), keyOrID)
}

// roleRead returns a role as the API returns it. A resource role lists the action
// groups of its resource that it grants, by key, after its actions, and has
// granted_to: null until a derivation first granted the role, and from then on
// the derivations that grant it and the conditions stored on the role (see
// grantedTo). A top-level role lists its permissions as stored, including
// resource:group for a group it grants. The caller holds s.mu.
func (s *Server) roleRead(resource, role map[string]any) map[string]any {
	if resource == nil {
		return role
	}
	read := maps.Clone(role)
	read["permissions"] = actionsThenGroups(role["permissions"],
		s.actionGroupsOf(str(resource, "key")))
	read["granted_to"] = nil
	if block, derived := role[grantedToField].(map[string]any); derived {
		read["granted_to"] = map[string]any{
			"id":              role["id"],
			"users_with_role": s.grantsTo(str(resource, "key"), str(role, "key")),
			"when":            block["when"],
		}
	}
	return read
}

// actionsThenGroups returns a resource role's permissions in the order the API
// lists them: the actions first, then the keys of the resource's action groups,
// each part in the order the role was given them.
func actionsThenGroups(permissions any, groups map[string]map[string]any) []any {
	stored, _ := permissions.([]any)
	ordered := []any{}
	var granted []any
	for _, permission := range stored {
		key, _ := permission.(string)
		if _, isGroup := groups[key]; isGroup {
			granted = append(granted, permission)
		} else {
			ordered = append(ordered, permission)
		}
	}
	return append(ordered, granted...)
}

// stringList reads a JSON list of strings.
func stringList(value any) ([]string, bool) {
	list, ok := value.([]any)
	if !ok {
		return nil, false
	}
	result := make([]string, 0, len(list))
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		result = append(result, text)
	}
	return result, true
}
