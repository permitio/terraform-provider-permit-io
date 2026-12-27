package mockpermit

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	resourceCollection  = "resources"
	resourcesPattern    = "/v2/schema/{proj_id}/{env_id}/resources"
	resourcePattern     = resourcesPattern + "/{resource_id}"
	attributeCollection = "resource_attributes"
	attributesPattern   = resourcePattern + "/attributes"
	attributePattern    = attributesPattern + "/{attribute_id}"
)

// UserResourceID is the ID of __user, and TenantResourceID the ID of __tenant,
// the built-in resources that hold user and tenant attributes. Each exists in
// every environment, so the fake serves it as the parent of attributes without
// storing it.
const (
	UserResourceID    = "00000000000040009000000000000001"
	userResourceKey   = "__user"
	TenantResourceID  = "00000000000040009000000000000002"
	tenantResourceKey = "__tenant"
)

// blocks are a resource's actions or attribute definitions by key.
type blocks = map[string]map[string]any

// resourceFields are the fields of the API's ResourceUpdate request model, which
// with key are those of ResourceCreate. The fake fails the test on roles and
// relations, which create roles and relations it does not model.
var resourceFields = []string{
	"name", "urn", "description", "actions", "type_attributes", "attributes", "roles",
	"relations", "v1compat_path", "v1compat_type", "v1compat_name",
}

// blockFields are the fields of the API's ActionBlockEditable and
// AttributeBlockEditable request models, by the resource field that holds them.
var blockFields = map[string][]string{
	"actions":    {"name", "description", "attributes", "v1compat_name", "v1compat_path"},
	"attributes": {"type", "description"},
}

// attributeTypes are the values of the API's AttributeType.
var attributeTypes = []string{
	"bool", "number", "string", "time", "array", "json", "object", "object_array",
}

// Resources serves the resource operations permitio_resource calls: create, and
// get, update and delete by key or ID. The fake keeps a resource's actions in the
// resource, its attributes as resource attributes and its action groups as
// ResourceActionGroups stores them, and returns them all in the resource the way
// the API does. A delete takes with it the resource's attributes, action groups and
// roles, the relations and derivations that name it, and the permissions of
// top-level roles on it, as the API does, so a resource created again with the same
// key starts without them. The patterns of the create, get and update are written
// out whole: the provider package resources sends these requests itself, through
// apiclient.
var Resources = Routes{
	{
		"POST /v2/schema/{proj_id}/{env_id}/resources",
		"resources.ResourceCreate (HTTP)", (*Server).createResource,
	},
	{
		"GET /v2/schema/{proj_id}/{env_id}/resources/{resource_id}",
		"resources.ResourceRead (HTTP)", (*Server).getResource,
	},
	{
		"PATCH /v2/schema/{proj_id}/{env_id}/resources/{resource_id}",
		"resources.ResourceUpdate (HTTP)", (*Server).updateResource,
	},
	{"DELETE " + resourcePattern, "Resources.Delete", (*Server).deleteResource},
}

// ResourceAttributes serves the attribute operations permitio_user_attribute
// calls: create, and get, update and delete by key or ID. It serves them for any
// resource; permitio_user_attribute uses the built-in __user resource. The patterns
// of the create, get and update are written out whole: the provider package
// user_attributes sends these requests itself, through apiclient.
var ResourceAttributes = Routes{
	{
		"POST /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes",
		"user_attributes.Create (HTTP)", (*Server).createAttribute,
	},
	{
		"GET /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes/{attribute_id}",
		"user_attributes.Read (HTTP)", (*Server).getAttribute,
	},
	{
		"PATCH /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes/{attribute_id}",
		"user_attributes.Update (HTTP)", (*Server).updateAttribute,
	},
	{"DELETE " + attributePattern, "ResourceAttributes.Delete", (*Server).deleteAttribute},
}

// TenantAttributes serves the attribute operations permitio_tenant_attribute calls
// on the built-in __tenant resource: create, and get, update and delete by key or
// ID. It reuses the generic resource-attribute handlers; the provider package
// tenant_attributes sends every request itself, through apiclient, so each
// operation is an HTTP route whose pattern is written out whole.
var TenantAttributes = Routes{
	{
		"POST /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes",
		"tenant_attributes.Create (HTTP)", (*Server).createAttribute,
	},
	{
		"GET /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes/{attribute_id}",
		"tenant_attributes.Read (HTTP)", (*Server).getAttribute,
	},
	{
		"PATCH /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes/{attribute_id}",
		"tenant_attributes.Update (HTTP)", (*Server).updateAttribute,
	},
	{
		"DELETE /v2/schema/{proj_id}/{env_id}/resources/{resource_id}/attributes/{attribute_id}",
		"tenant_attributes.Delete (HTTP)", (*Server).deleteAttribute,
	},
}

func (s *Server) createResource(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, append([]string{"key"}, resourceFields...)...) ||
		!s.unmodelledFieldsUnset(w, r, body, "roles", "relations") ||
		!s.objectOrNullIfGiven(w, body, "type_attributes") {
		return
	}
	key := str(body, "key")
	actions, actionsErr := readBlocks("actions", body["actions"])
	attributes, attributesErr := readBlocks("attributes", body["attributes"])
	if err := errors.Join(actionsErr, attributesErr); err != nil {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", err.Error())
		return
	}
	if !apiKeyForm.MatchString(key) || str(body, "name") == "" || actions == nil {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key, name and actions are required, and key holds only letters, digits, - and _")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resources := s.collection(resourceCollection)
	if _, exists := resources[key]; exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY", "resource "+key+" already exists")
		return
	}
	resource := s.newObject()
	maps.Copy(resource, body)
	delete(resource, "attributes")
	resource["actions"] = s.withIDs(nil, actions)
	resources[key] = resource
	s.storeAttributes(resource, s.withIDs(nil, attributes))
	s.writeJSON(w, http.StatusOK, s.resourceRead(resource))
}

func (s *Server) getResource(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.find(resourceCollection, r.PathValue("resource_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return
	}
	s.writeJSON(w, http.StatusOK, s.resourceRead(resource))
}

// updateResource overwrites each field the body provides, as the API's reference
// describes this PATCH, keeping the IDs of the actions and attributes whose keys stay.
// Like the API, it keeps the actions or attributes when the body leaves them out,
// keeps the attributes when the body nulls them, answers a null actions with a
// 422, and deletes every attribute for an empty attributes object. The API also
// deletes the resource sets whose conditions name a deleted attribute; the fake
// keeps them.
func (s *Server) updateResource(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, resourceFields...) ||
		!s.unmodelledFieldsUnset(w, r, body, "roles", "relations") ||
		!s.objectOrNullIfGiven(w, body, "type_attributes") {
		return
	}
	actionsValue, patchesActions := body["actions"]
	if patchesActions && actionsValue == nil {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"actions may not be null")
		return
	}
	actions, actionsErr := readBlocks("actions", actionsValue)
	attributesValue, patchesAttributes := body["attributes"]
	patchesAttributes = patchesAttributes && attributesValue != nil
	attributes, attributesErr := readBlocks("attributes", attributesValue)
	if err := errors.Join(actionsErr, attributesErr); err != nil {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.find(resourceCollection, r.PathValue("resource_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return
	}
	storedActions, _ := resource["actions"].(blocks)
	storedAttributes := s.attributeBlocks(resource)
	var unconfirmed []string
	if patchesActions {
		unconfirmed = append(unconfirmed, leftOut("actions", storedActions, actions)...)
	}
	if patchesAttributes && len(attributes) > 0 {
		unconfirmed = append(unconfirmed, leftOut("attributes", storedAttributes, attributes)...)
	}
	if len(unconfirmed) > 0 {
		s.refuseUnconfirmed(w, r, fmt.Sprintf("the body leaves out %q", unconfirmed))
		return
	}
	maps.Copy(resource, body)
	resource["actions"] = storedActions
	if patchesActions {
		resource["actions"] = s.withIDs(storedActions, actions)
	}
	if patchesAttributes {
		s.deleteAttributes(resource)
		s.storeAttributes(resource, s.withIDs(storedAttributes, attributes))
	}
	delete(resource, "attributes")
	s.writeJSON(w, http.StatusOK, s.resourceRead(resource))
}

// deleteResource deletes a resource with what the API deletes with it; see
// deleteResourceData. It keeps the resource sets and instances on it, and fails
// the test on a request for one, since whether the API deletes them too is
// unconfirmed; see ConditionSets and ResourceInstances.
func (s *Server) deleteResource(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.find(resourceCollection, r.PathValue("resource_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return
	}
	s.deleteResourceData(resource)
	w.WriteHeader(http.StatusNoContent)
}

// deleteResourceData deletes a resource with what the API deletes with it: its
// actions, attributes, action groups and roles, the relations and derivations that
// name it, and
// the permissions of top-level roles on its actions and action groups. A resource
// created again with the same key has none of them. The caller holds s.mu.
func (s *Server) deleteResourceData(resource map[string]any) {
	key := str(resource, "key")
	s.deleteAttributes(resource)
	s.deleteActionGroups(key)
	maps.DeleteFunc(s.collection(resourceRoleCollection),
		func(_ string, role map[string]any) bool { return role["resource"] == key })
	maps.DeleteFunc(s.collection(relationCollection),
		func(_ string, relation map[string]any) bool {
			return relation["object_resource"] == key || relation["subject_resource"] == key
		})
	maps.DeleteFunc(s.collection(implicitGrantCollection),
		func(_ string, grant map[string]any) bool {
			rule, _ := grant["rule"].(map[string]any)
			return grant["resource"] == key || rule["on_resource"] == key
		})
	for _, role := range s.collection(roleCollection) {
		permissions, _ := role["permissions"].([]any)
		role["permissions"] = slices.DeleteFunc(slices.Clone(permissions), func(p any) bool {
			permission, _ := p.(string)
			return strings.HasPrefix(permission, key+":")
		})
	}
	delete(s.collection(resourceCollection), key)
}

func (s *Server) createAttribute(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "key", "type", "description") {
		return
	}
	key := str(body, "key")
	if !apiKeyForm.MatchString(key) || body["type"] == nil {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"key and type are required, and key holds only letters, digits, - and _")
		return
	}
	if err := checkAttributeType(body["type"]); err != nil {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.pathResource(w, r)
	if !ok {
		return
	}
	if _, _, exists := s.findChild(attributeCollection, str(resource, "key"), key); exists {
		s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY", "attribute "+key+" already exists")
		return
	}
	s.storeAttributes(resource, s.withIDs(nil, blocks{key: body}))
	_, attribute, _ := s.findChild(attributeCollection, str(resource, "key"), key)
	s.writeJSON(w, http.StatusOK, attribute)
}

func (s *Server) getAttribute(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, attribute, ok := s.pathAttribute(w, r); ok {
		s.writeJSON(w, http.StatusOK, attribute)
	}
}

func (s *Server) updateAttribute(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "type", "description") {
		return
	}
	if attributeType, given := body["type"]; given {
		if err := checkAttributeType(attributeType); err != nil {
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", err.Error())
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, attribute, ok := s.pathAttribute(w, r); ok {
		maps.Copy(attribute, body)
		s.writeJSON(w, http.StatusOK, attribute)
	}
}

func (s *Server) deleteAttribute(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if storedKey, _, ok := s.pathAttribute(w, r); ok {
		delete(s.collection(attributeCollection), storedKey)
		w.WriteHeader(http.StatusNoContent)
	}
}

// pathAttribute returns the attribute the request path names and the key it is
// stored under, or writes a 404 and returns false. The caller holds s.mu.
func (s *Server) pathAttribute(w http.ResponseWriter, r *http.Request) (
	string, map[string]any, bool,
) {
	resource, ok := s.pathResource(w, r)
	if !ok {
		return "", nil, false
	}
	storedKey, attribute, ok := s.findChild(attributeCollection, str(resource, "key"),
		r.PathValue("attribute_id"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "attribute not found")
	}
	return storedKey, attribute, ok
}

// pathResource returns the resource the request path names as the parent of the
// object it operates on, or writes a 404 and returns false. It knows the built-in
// __user and __tenant resources. The caller holds s.mu.
func (s *Server) pathResource(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	return s.parentResource(w, r.PathValue("resource_id"))
}

// parentResource returns the resource with this key or ID, or writes a 404 and
// returns false. It knows the built-in __user and __tenant resources. The caller
// holds s.mu.
func (s *Server) parentResource(w http.ResponseWriter, keyOrID string) (map[string]any, bool) {
	if keyOrID == userResourceKey || sameID(UserResourceID, keyOrID) {
		return map[string]any{"key": userResourceKey, "id": UserResourceID}, true
	}
	if keyOrID == tenantResourceKey || sameID(TenantResourceID, keyOrID) {
		return map[string]any{"key": tenantResourceKey, "id": TenantResourceID}, true
	}
	resource, ok := s.find(resourceCollection, keyOrID)
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "resource "+keyOrID+" not found")
	}
	return resource, ok
}

// AddActionGroup stores an action group of the resource with key resourceKey, made
// of the resource's actions in actions, the way the API creates one, with its key
// as its name. A test of a role that grants a group made outside Terraform adds it
// this way. The resource then lists the group in its action_groups, a resource role
// that grants it lists it after its actions, as the API does, and
// ResourceActionGroups serves it. AddActionGroup fails the test when the resource
// does not exist, when an action or another group of the resource has the key, or
// when actions names an action the resource does not have.
func (s *Server) AddActionGroup(resourceKey, key string, actions ...string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, ok := s.collection(resourceCollection)[resourceKey]
	if !ok {
		s.t.Errorf("mockpermit: AddActionGroup: the resource %s does not exist", resourceKey)
		return
	}
	resourceActions, _ := resource["actions"].(blocks)
	_, isAction := resourceActions[key]
	_, isGroup := s.actionGroupsOf(resourceKey)[key]
	if key == "" || isAction || isGroup {
		s.t.Errorf("mockpermit: AddActionGroup: %q is empty, or an action or group of %s "+
			"already has it as its key", key, resourceKey)
		return
	}
	for _, action := range actions {
		if _, ok := resourceActions[action]; !ok {
			s.t.Errorf("mockpermit: AddActionGroup: %s has no action %s", resourceKey, action)
			return
		}
	}
	members := []any{}
	for _, action := range slices.Sorted(slices.Values(actions)) {
		members = append(members, action)
	}
	group := s.newObject()
	group["resource_id"] = resource["id"]
	group["key"] = key
	group["name"] = key
	group["description"] = nil
	group["attributes"] = nil
	group["actions"] = members
	s.collection(actionGroupCollection)[childKey(resourceKey, key)] = group
}

// resourceRead returns a resource as the API returns it, with its attributes and
// its action groups. The caller holds s.mu.
func (s *Server) resourceRead(resource map[string]any) map[string]any {
	read := maps.Clone(resource)
	read["attributes"] = s.attributeBlocks(resource)
	read["action_groups"] = s.actionGroupBlocks(str(resource, "key"))
	return read
}

// attributeBlocks returns a resource's attributes shaped like the attribute
// blocks in a resource. The caller holds s.mu.
func (s *Server) attributeBlocks(resource map[string]any) blocks {
	result := blocks{}
	for _, attribute := range s.collection(attributeCollection) {
		if attribute["resource_key"] != resource["key"] {
			continue
		}
		block := map[string]any{}
		for _, field := range []string{"id", "key", "type", "description"} {
			if value, ok := attribute[field]; ok {
				block[field] = value
			}
		}
		result[str(attribute, "key")] = block
	}
	return result
}

// storeAttributes stores attribute blocks, which already have IDs, as attributes
// of the resource. The caller holds s.mu.
func (s *Server) storeAttributes(resource map[string]any, definitions blocks) {
	attributes := s.collection(attributeCollection)
	for key, block := range definitions {
		attribute := map[string]any{
			"resource_id":     resource["id"],
			"resource_key":    resource["key"],
			"organization_id": OrganizationID,
			"project_id":      ProjectID,
			"environment_id":  EnvironmentID,
			"created_at":      timestamp,
			"updated_at":      timestamp,
			"built_in":        false,
		}
		maps.Copy(attribute, block)
		attributes[childKey(str(resource, "key"), key)] = attribute
	}
}

// deleteAttributes deletes every attribute of the resource. The caller holds s.mu.
func (s *Server) deleteAttributes(resource map[string]any) {
	ofResource := func(_ string, attribute map[string]any) bool {
		return attribute["resource_key"] == resource["key"]
	}
	maps.DeleteFunc(s.collection(attributeCollection), ofResource)
}

// readBlocks reads a resource's actions or attributes from a request body: an
// object of objects by key, each with only the fields of its request model in
// blockFields, for an action attributes that are an object or null, and for an
// attribute a type of the API's. It returns nil for a field that is missing or
// null.
func readBlocks(field string, value any) (blocks, error) {
	if value == nil {
		return nil, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not an object", field)
	}
	result := blocks{}
	for _, key := range slices.Sorted(maps.Keys(object)) {
		block, ok := object[key].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s.%s is not an object", field, key)
		}
		for _, name := range slices.Sorted(maps.Keys(block)) {
			if !slices.Contains(blockFields[field], name) {
				return nil, fmt.Errorf("%s.%s has the unknown field %s", field, key, name)
			}
		}
		if field == "attributes" {
			if err := checkAttributeType(block["type"]); err != nil {
				return nil, fmt.Errorf("%s.%s: %w", field, key, err)
			}
		}
		if _, isObject := block["attributes"].(map[string]any); field == "actions" &&
			block["attributes"] != nil && !isObject {
			return nil, fmt.Errorf("%s.%s.attributes is neither an object nor null", field, key)
		}
		result[key] = block
	}
	return result, nil
}

// checkAttributeType returns an error unless value, an attribute's type, is one of
// the API's attribute types.
func checkAttributeType(value any) error {
	if name, ok := value.(string); ok && slices.Contains(attributeTypes, name) {
		return nil
	}
	return fmt.Errorf("type is %v, want one of %q", value, attributeTypes)
}

// leftOut lists what a PATCH that provides a resource's actions or attributes
// leaves out: a stored block, or a field of a stored block that is not null. The
// API deletes a block left out of a PATCH, together with the role permissions and
// resource sets that use it, which the fake does not model, and what it does with
// a field left out of a block is unconfirmed, so the fake refuses both rather than
// guess. A null field stays null either way.
func leftOut(field string, stored, patch blocks) []string {
	var missing []string
	for key, block := range stored {
		patchBlock, ok := patch[key]
		if !ok {
			missing = append(missing, field+"."+key)
			continue
		}
		for name := range block {
			if _, ok := patchBlock[name]; !ok && name != "id" && name != "key" &&
				block[name] != nil {
				missing = append(missing, field+"."+key+"."+name)
			}
		}
	}
	slices.Sort(missing)
	return missing
}

// withIDs returns copies of the blocks with a key and an ID in each: the ID of the
// stored block with the same key, or a new one. New IDs are given in key order, so
// they do not depend on map order. The caller holds s.mu.
func (s *Server) withIDs(stored, patch blocks) blocks {
	result := blocks{}
	for _, key := range slices.Sorted(maps.Keys(patch)) {
		block := maps.Clone(patch[key])
		block["key"] = key
		if old, ok := stored[key]; ok {
			block["id"] = old["id"]
		} else {
			block["id"] = s.newID()
		}
		result[key] = block
	}
	return result
}
