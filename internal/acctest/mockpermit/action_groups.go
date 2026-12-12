package mockpermit

import (
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const actionGroupCollection = "resource_action_groups"

// apiKeyForm is the spec's pattern for the key of an action group, an environment, a
// project, a proxy config, a resource, a resource attribute, a role or a tenant.
var apiKeyForm = regexp.MustCompile(`^[A-Za-z0-9\-_]+$`)

// ResourceActionGroups serves the action group operations that
// permitio_resource_action_group sends through apiclient: create, and get, update
// and delete by key or ID, under a resource named by key or ID. The fake stores a
// group apart from its resource, under resource:key, and the resource lists its
// groups in action_groups, as the API does. A group's actions are actions of its
// resource, named by key or ID and returned by key in key order. An unknown one is
// a 404, and a group cannot have the key of an action of its resource (a 409); the
// API is expected to answer both so, which no acceptance test confirms yet. A PATCH
// overwrites each field it has, an explicit null included, and replaces the actions
// only when it has them. Deleting a group that a role still grants fails in the
// API; what it answers is unconfirmed, so the fake refuses it. A resource's delete
// takes its groups with it. The patterns and operations are written out whole: the
// provider package resource_action_groups sends these requests itself, through
// apiclient.
var ResourceActionGroups = Routes{
	{
		"POST /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/action_groups",
		"resource_action_groups.create (HTTP)", (*Server).createActionGroup,
	},
	{
		"GET /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/action_groups/{action_group_id}",
		"resource_action_groups.read (HTTP)", (*Server).getActionGroup,
	},
	{
		"PATCH /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/action_groups/{action_group_id}",
		"resource_action_groups.update (HTTP)", (*Server).updateActionGroup,
	},
	{
		"DELETE /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/action_groups/{action_group_id}",
		"resource_action_groups.delete (HTTP)", (*Server).deleteActionGroup,
	},
}

func (s *Server) createActionGroup(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "key", "name", "description", "attributes",
		"actions") || !s.actionGroupFieldsValid(w, body) {
		return
	}
	key := str(body, "key")
	if !apiKeyForm.MatchString(key) || str(body, "name") == "" {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key and name are required, and key holds only letters, digits, - and _")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.find(resourceCollection, r.PathValue("resource_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return
	}
	resourceKey := str(resource, "key")
	actions, _ := resource["actions"].(blocks)
	if _, isAction := actions[key]; isAction {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY", "cannot create action group "+
			key+", an action with this key already exists on the resource")
		return
	}
	groups := s.collection(actionGroupCollection)
	if _, exists := groups[childKey(resourceKey, key)]; exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
			"action group "+key+" already exists")
		return
	}
	members, ok := s.groupMembers(w, resource, body["actions"])
	if !ok {
		return
	}
	group := s.newObject()
	group["resource_id"] = resource["id"]
	group["key"] = key
	group["name"] = body["name"]
	group["description"] = body["description"]
	group["attributes"] = body["attributes"]
	group["actions"] = members
	groups[childKey(resourceKey, key)] = group
	s.writeJSON(w, http.StatusOK, group)
}

func (s *Server) getActionGroup(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, group, ok := s.pathActionGroup(w, r); ok {
		s.writeJSON(w, http.StatusOK, group)
	}
}

// updateActionGroup overwrites each field the body has; see ResourceActionGroups.
func (s *Server) updateActionGroup(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "name", "description", "attributes", "actions") ||
		!s.actionGroupFieldsValid(w, body) {
		return
	}
	if name, given := body["name"]; given && name == nil {
		s.refuseUnconfirmed(w, r, "the body sets name to null")
		return
	}
	actionsValue, patchesActions := body["actions"]
	if patchesActions && actionsValue == nil {
		s.refuseUnconfirmed(w, r, "the body sets actions to null")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, _, group, ok := s.pathActionGroup(w, r)
	if !ok {
		return
	}
	update := maps.Clone(body)
	if patchesActions {
		members, ok := s.groupMembers(w, resource, actionsValue)
		if !ok {
			return
		}
		update["actions"] = members
	}
	maps.Copy(group, update)
	s.writeJSON(w, http.StatusOK, group)
}

func (s *Server) deleteActionGroup(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, storedKey, group, ok := s.pathActionGroup(w, r)
	if !ok {
		return
	}
	if role := s.roleGranting(str(resource, "key"), str(group, "key")); role != "" {
		s.refuseUnconfirmed(w, r, "the role "+role+" still grants the action group")
		return
	}
	delete(s.collection(actionGroupCollection), storedKey)
	w.WriteHeader(http.StatusNoContent)
}

// actionGroupFieldsValid answers 422 and returns false when a field of an action
// group body has a type its request model does not allow: a name that is not a
// string, a description that is neither a string nor null, attributes that are
// neither an object nor null, or actions that are not a list of strings. A null
// name or actions passes here; see updateActionGroup.
func (s *Server) actionGroupFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	var problems []string
	if name, given := body["name"]; given && name != nil {
		if _, ok := name.(string); !ok {
			problems = append(problems, "name is not a string")
		}
	}
	if description := body["description"]; description != nil {
		if _, ok := description.(string); !ok {
			problems = append(problems, "description is neither a string nor null")
		}
	}
	if attributes := body["attributes"]; attributes != nil {
		if _, ok := attributes.(map[string]any); !ok {
			problems = append(problems, "attributes is neither an object nor null")
		}
	}
	if actions := body["actions"]; actions != nil {
		if _, ok := stringList(actions); !ok {
			problems = append(problems, "actions is not a list of strings")
		}
	}
	if len(problems) == 0 {
		return true
	}
	s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
		strings.Join(problems, "; "))
	return false
}

// groupMembers returns the actions of resource that value, the actions of an action
// group body, names by key or ID, as their keys in key order, as the API stores
// them. A missing value is the spec's default of none. It answers 404 and returns
// false when value names an action the resource does not have. The caller holds
// s.mu and has checked value with actionGroupFieldsValid.
func (s *Server) groupMembers(w http.ResponseWriter, resource map[string]any, value any) (
	[]any, bool,
) {
	names, _ := stringList(value)
	actions, _ := resource["actions"].(blocks)
	members := []string{}
	for _, name := range names {
		key, found := "", false
		for actionKey, action := range actions {
			if actionKey == name || sameID(action["id"], name) {
				key, found = actionKey, true
				break
			}
		}
		if !found {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND",
				fmt.Sprintf("resource %s has no action %s", str(resource, "key"), name))
			return nil, false
		}
		members = append(members, key)
	}
	slices.Sort(members)
	result := make([]any, 0, len(members))
	for _, member := range members {
		result = append(result, member)
	}
	return result, true
}

// pathActionGroup returns the resource and the action group that the request path
// names, and the key the group is stored under, or writes a 404 and returns false.
// The caller holds s.mu.
func (s *Server) pathActionGroup(w http.ResponseWriter, r *http.Request) (
	resource map[string]any, storedKey string, group map[string]any, ok bool,
) {
	resource, ok = s.find(resourceCollection, r.PathValue("resource_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return nil, "", nil, false
	}
	storedKey, group, ok = s.findChild(actionGroupCollection, str(resource, "key"),
		r.PathValue("action_group_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "action group not found")
	}
	return resource, storedKey, group, ok
}

// actionGroupsOf returns the action groups of the resource with key resourceKey,
// by key. The caller holds s.mu.
func (s *Server) actionGroupsOf(resourceKey string) map[string]map[string]any {
	groups := map[string]map[string]any{}
	for storedKey, group := range s.collection(actionGroupCollection) {
		if strings.HasPrefix(storedKey, childKey(resourceKey, "")) {
			groups[str(group, "key")] = group
		}
	}
	return groups
}

// actionGroupBlocks returns the action groups of the resource with key resourceKey
// as the resource's action_groups lists them: the keys of each group's actions, by
// group key. The caller holds s.mu.
func (s *Server) actionGroupBlocks(resourceKey string) map[string]any {
	blocks := map[string]any{}
	for key, group := range s.actionGroupsOf(resourceKey) {
		blocks[key] = group["actions"]
	}
	return blocks
}

// deleteActionGroups deletes every action group of the resource with key
// resourceKey. The caller holds s.mu.
func (s *Server) deleteActionGroups(resourceKey string) {
	maps.DeleteFunc(s.collection(actionGroupCollection),
		func(storedKey string, _ map[string]any) bool {
			return strings.HasPrefix(storedKey, childKey(resourceKey, ""))
		})
}

// roleGranting returns the key of a role that grants the action group with key
// groupKey of the resource with key resourceKey: a role of the resource that lists
// the group's key, or a top-level role that lists resourceKey:groupKey. It returns
// "" when no role grants the group. The first such role in key order is returned.
// The caller holds s.mu.
func (s *Server) roleGranting(resourceKey, groupKey string) string {
	resourceRoles := s.collection(resourceRoleCollection)
	for _, storedKey := range slices.Sorted(maps.Keys(resourceRoles)) {
		permissions, _ := stringList(resourceRoles[storedKey]["permissions"])
		if strings.HasPrefix(storedKey, childKey(resourceKey, "")) &&
			slices.Contains(permissions, groupKey) {
			return storedKey
		}
	}
	roles := s.collection(roleCollection)
	for _, key := range slices.Sorted(maps.Keys(roles)) {
		permissions, _ := stringList(roles[key]["permissions"])
		if slices.Contains(permissions, resourceKey+":"+groupKey) {
			return key
		}
	}
	return ""
}
