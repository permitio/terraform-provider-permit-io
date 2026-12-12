package mockpermit

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	setRuleCollection = "set_rules"
	setRulesPattern   = "/v2/facts/{proj_id}/{env_id}/set_rules"
	// generatedSetPrefix starts the key of the user set the API generates for each
	// top-level role and of the resource set it generates for each resource; the
	// rest of the key is the role's or the resource's key.
	generatedSetPrefix = "__autogen_"
)

// ConditionSetRules serves the set rule operations permitio_condition_set_rule
// calls: assign a permission to a user set on a resource set, list the rules that
// match a filter, and unassign. The sets are named by key, and the permission as
// resource:action or by the action's ID; it must be an action of the resource set's
// resource. A body that sets is_role names a top-level role in user_set, and one
// that sets is_resource names a resource in resource_set: as the API is expected
// to, which TestAccConditionSetRuleForRole checks, the fake then puts
// generatedSetPrefix before the key, unless it is there already, and answers and
// lists the rule with the keys of the sets the API generates for the role and the
// resource. The fake does not store those generated sets; it reads a set key with
// the prefix as the role or resource after it. The list's permission filter matches
// the action's key or ID but not resource:action, as the API does. Unassigning a
// permission that is not granted is skipped, as the API's reference describes it.
// Assigning one that is already granted is skipped too, but what the API returns
// then is unconfirmed, so the fake fails the test on it. The API deletes a set's
// rules with the set, and may delete the rules on a resource set with its resource;
// the fake keeps such rules, also those of a deleted role or resource whose
// generated set they name, so that StoredKeys lists them, and fails the test on a
// request that names such a resource set or a list that would return such a rule.
var ConditionSetRules = Routes{
	{
		"POST " + setRulesPattern, "conditionset_rules.Create (HTTP)",
		(*Server).assignSetPermission,
	},
	{
		"GET " + setRulesPattern, "ConditionSets.ListSetPermissions",
		(*Server).listSetPermissions,
	},
	{
		"DELETE " + setRulesPattern, "conditionset_rules.Delete (HTTP)",
		(*Server).unassignSetPermission,
	},
}

// setRule is what a set rule body names: the user set, the resource set, and the
// resource and action of the permission, all by key.
type setRule struct {
	userSet, resourceSet, resource, action string
}

// storedKey is the key the fake stores the rule under, which it also returns as
// the rule's key.
func (rule setRule) storedKey() string {
	return strings.Join([]string{rule.userSet, rule.permission(), rule.resourceSet}, ",")
}

// permission is the rule's permission written resource:action.
func (rule setRule) permission() string {
	return rule.resource + ":" + rule.action
}

func (s *Server) assignSetPermission(w http.ResponseWriter, r *http.Request) {
	s.withSetRule(w, r, func(rule setRule) {
		rules := s.collection(setRuleCollection)
		if _, exists := rules[rule.storedKey()]; exists {
			s.refuseUnconfirmed(w, r, "the body assigns a permission that is already granted")
			return
		}
		stored := s.newObject()
		stored["key"] = rule.storedKey()
		stored["user_set"] = rule.userSet
		stored["permission"] = rule.permission()
		stored["resource_set"] = rule.resourceSet
		rules[rule.storedKey()] = stored
		s.writeJSON(w, http.StatusOK, []any{stored})
	})
}

func (s *Server) unassignSetPermission(w http.ResponseWriter, r *http.Request) {
	s.withSetRule(w, r, func(rule setRule) {
		delete(s.collection(setRuleCollection), rule.storedKey())
		w.WriteHeader(http.StatusNoContent)
	})
}

// listSetPermissions returns the rules that match every filter in the query, in
// a fixed order. It fails the test on any other query parameter, including the
// spec's page and per_page, which the fake does not model.
func (s *Server) listSetPermissions(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	for name := range query {
		if !slices.Contains([]string{"user_set", "permission", "resource_set"}, name) {
			s.t.Errorf("mockpermit: %s %s: the fake does not model the query parameter %s; "+
				"add it to the mock if the provider should send it", r.Method, r.URL.Path, name)
			s.writeError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED",
				"not modelled in mockpermit")
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range []string{"user_set", "resource_set"} {
		if !query.Has(name) {
			continue
		}
		set, ok := s.find(conditionSetCollection, query.Get(name))
		switch {
		case ok && set["key"] != query.Get(name):
			s.refuseUnconfirmed(w, r, "the query names the "+name+" by ID")
			return
		case ok && s.resourceDeleted(set):
			s.refuseUnconfirmed(w, r, "the query names a resource set whose resource was deleted")
			return
		}
	}
	rules := s.collection(setRuleCollection)
	matching := []any{}
	for _, storedKey := range slices.Sorted(maps.Keys(rules)) {
		rule := rules[storedKey]
		if query.Has("user_set") && rule["user_set"] != query.Get("user_set") ||
			query.Has("resource_set") && rule["resource_set"] != query.Get("resource_set") ||
			query.Has("permission") && !s.permissionFilterMatches(rule, query.Get("permission")) {
			continue
		}
		if s.orphanedRule(rule) {
			s.t.Errorf("mockpermit: %s %s: the rule %s matches the query, but its user set or "+
				"resource set, or the resource set's resource, was deleted; the fake keeps such "+
				"rules only so that StoredKeys lists them", r.Method, r.URL.Path, storedKey)
			s.writeError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED",
				"not modelled in mockpermit")
			return
		}
		matching = append(matching, rule)
	}
	s.writeJSON(w, http.StatusOK, matching)
}

// orphanedRule reports whether a stored rule's user set or resource set, or the
// resource set's resource, was deleted after the rule was assigned. A generated
// set is deleted with its role or resource. The caller holds s.mu.
func (s *Server) orphanedRule(rule map[string]any) bool {
	sets := s.collection(conditionSetCollection)
	userSetExists := false
	if role, generated := strings.CutPrefix(str(rule, "user_set"), generatedSetPrefix); generated {
		_, userSetExists = s.collection(roleCollection)[role]
	} else {
		_, userSetExists = sets[str(rule, "user_set")]
	}
	resourceSetKey := str(rule, "resource_set")
	if resource, generated := strings.CutPrefix(resourceSetKey, generatedSetPrefix); generated {
		_, exists := s.collection(resourceCollection)[resource]
		return !userSetExists || !exists
	}
	resourceSet, resourceSetExists := sets[resourceSetKey]
	return !userSetExists || !resourceSetExists || s.resourceDeleted(resourceSet)
}

// permissionFilterMatches reports whether the list's permission filter matches a
// stored rule: the filter must be the key or the ID of the rule's action. The
// caller holds s.mu.
func (s *Server) permissionFilterMatches(rule map[string]any, filter string) bool {
	resourceKey, actionKey, _ := strings.Cut(str(rule, "permission"), ":")
	if filter == actionKey {
		return true
	}
	resource, ok := s.collection(resourceCollection)[resourceKey]
	if !ok {
		return false
	}
	actions, _ := resource["actions"].(blocks)
	return sameID(actions[actionKey]["id"], filter)
}

// withSetRule reads the rule a set rule body describes and calls do with it,
// holding s.mu. It writes a 422 or 404 instead when the body is incomplete or
// names a set, a role, a resource or an action that does not exist.
func (s *Server) withSetRule(w http.ResponseWriter, r *http.Request, do func(rule setRule)) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "user_set", "permission", "resource_set", "is_role",
		"is_resource") {
		return
	}
	userSetKey, permission := str(body, "user_set"), str(body, "permission")
	resourceSetKey := str(body, "resource_set")
	if userSetKey == "" || permission == "" || resourceSetKey == "" {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"user_set, permission and resource_set are required")
		return
	}
	isRole, ok := s.flag(w, body, "is_role")
	if !ok {
		return
	}
	isResource, ok := s.flag(w, body, "is_resource")
	if !ok {
		return
	}
	if isRole && !strings.HasPrefix(userSetKey, generatedSetPrefix) {
		userSetKey = generatedSetPrefix + userSetKey
	}
	if isResource && !strings.HasPrefix(resourceSetKey, generatedSetPrefix) {
		resourceSetKey = generatedSetPrefix + resourceSetKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.userSetExists(w, r, userSetKey) {
		return
	}
	resource, ok := s.resourceSetResource(w, r, resourceSetKey)
	if !ok {
		return
	}
	resourceKey, actionKey, ok := resourceAction(resource, permission)
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND",
			"permission "+permission+" is not an action of the resource set's resource")
		return
	}
	do(setRule{
		userSet: userSetKey, resourceSet: resourceSetKey, resource: resourceKey, action: actionKey,
	})
}

// flag returns the value of the boolean field name of a set rule body, false when
// the body leaves it out. It writes a 422 and returns false as its second value
// when the field is not a boolean.
func (s *Server) flag(w http.ResponseWriter, body map[string]any, name string) (bool, bool) {
	value, given := body[name]
	if !given {
		return false, true
	}
	set, ok := value.(bool)
	if !ok {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			name+" must be a boolean")
	}
	return set, ok
}

// userSetExists reports whether the user set with key exists: the user set the API
// generates for a top-level role, when key starts with generatedSetPrefix, or a
// user set. It writes a 404 or 422 and returns false otherwise. The caller holds
// s.mu.
func (s *Server) userSetExists(w http.ResponseWriter, r *http.Request, key string) bool {
	if role, generated := strings.CutPrefix(key, generatedSetPrefix); generated {
		if _, ok := s.collection(roleCollection)[role]; !ok {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", "user set "+key+" not found")
			return false
		}
		return true
	}
	userSet, ok := s.findKey(w, r, conditionSetCollection, key, "user set")
	if !ok {
		return false
	}
	if userSet["type"] != userSetType {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"user_set must be a user set and resource_set a resource set")
		return false
	}
	return true
}

// resourceSetResource returns the resource of the resource set with key: the
// resource after generatedSetPrefix for the resource set the API generates for it,
// or the resource of a resource set. It writes a 404, a 422 or a 501 and returns
// false otherwise. The caller holds s.mu.
func (s *Server) resourceSetResource(w http.ResponseWriter, r *http.Request, key string) (
	map[string]any, bool,
) {
	if resourceKey, generated := strings.CutPrefix(key, generatedSetPrefix); generated {
		resource, ok := s.collection(resourceCollection)[resourceKey]
		if !ok {
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource set "+key+" not found")
		}
		return resource, ok
	}
	resourceSet, ok := s.findKey(w, r, conditionSetCollection, key, "resource set")
	if !ok {
		return nil, false
	}
	if resourceSet["type"] != resourceSetType {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"user_set must be a user set and resource_set a resource set")
		return nil, false
	}
	if s.resourceDeleted(resourceSet) {
		s.refuseUnconfirmed(w, r, "the body names a resource set whose resource was deleted")
		return nil, false
	}
	// Every resource set has a resource_id, and resourceDeleted found its resource.
	resource, _ := s.find(resourceCollection, str(resourceSet, "resource_id"))
	return resource, true
}

// resourceAction returns the keys of the resource and of the action that a
// permission names on it, where the permission is resource:action or the action's
// ID.
func resourceAction(resource map[string]any, permission string) (string, string, bool) {
	resourceKey := str(resource, "key")
	actions, _ := resource["actions"].(blocks)
	if permissionResource, actionKey, isName := strings.Cut(permission, ":"); isName {
		_, exists := actions[actionKey]
		return resourceKey, actionKey, exists && permissionResource == resourceKey
	}
	for actionKey, action := range actions {
		if sameID(action["id"], permission) {
			return resourceKey, actionKey, true
		}
	}
	return "", "", false
}
