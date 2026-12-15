package mockpermit

import (
	"maps"
	"net/http"
	"slices"
	"strings"
)

const (
	relationshipTupleCollection = "relationship_tuples"
	relationshipTuplesPattern   = "/v2/facts/{proj_id}/{env_id}/relationship_tuples"
)

// RelationshipTuples serves the relationship tuple operations that
// permitio_relationship_tuple sends through apiclient: create, a list filtered by
// subject, relation and object, and delete by those three. A tuple names its
// subject and object instances as resource:key, and its relation by key: a
// relation of the object's resource whose subject resource is the subject's
// resource. Both instances must be in one tenant, which the tuple takes. The body's
// tenant is ignored for instances that exist, as the API reference describes it in
// the field description that the SDK's RelationshipTupleCreate keeps and the
// vendored spec drops: a tenant that is another one, or a tenant ID, does not
// change the tenant the tuple answers. A POST of a tuple that exists answers with
// that tuple, as the API does. The fake stores a tuple under
// object#relation@subject. A list is a bare array of tuples in the order they were
// created, the API's answer without include_total_count. The fake answers 404 to a
// POST or a DELETE when the relation is missing, and to a DELETE also when an
// instance is; the spec documents no 404 for either. The API creates an instance that
// a POST names and that does not exist, and what it answers to a DELETE of a tuple
// that does not exist is unconfirmed: the fake refuses both. Deleting an instance
// deletes its tuples, as the API does; whether deleting a relation, a resource or
// a tenant does is unconfirmed, so the fake refuses to list or delete a tuple left
// without one of them. The patterns and operations are written out whole: the
// provider package relationship_tuples sends these requests itself, through
// apiclient.
var RelationshipTuples = Routes{
	{
		"POST " + relationshipTuplesPattern, "relationship_tuples.create (HTTP)",
		(*Server).createRelationshipTuple,
	},
	{
		"GET " + relationshipTuplesPattern, "relationship_tuples.find (HTTP)",
		(*Server).listRelationshipTuples,
	},
	{
		"DELETE " + relationshipTuplesPattern, "relationship_tuples.delete (HTTP)",
		(*Server).deleteRelationshipTuple,
	},
}

// tupleKey is the key the fake stores a tuple under.
func tupleKey(subject, relation, object string) string {
	return object + "#" + relation + "@" + subject
}

func (s *Server) createRelationshipTuple(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "subject", "relation", "object", "tenant") ||
		!s.tupleFieldsValid(w, body) {
		return
	}
	if _, isString := body["tenant"].(string); body["tenant"] != nil && !isString {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"tenant is neither a string nor null")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	subject, relation, object, ok := s.tupleParts(w, r, body, true)
	if !ok {
		return
	}
	if subject["tenant_id"] != object["tenant_id"] {
		s.writeError(w, http.StatusBadRequest, "BAD_REQUEST",
			"the subject and the object of a relationship tuple must be in one tenant")
		return
	}
	tenant, found := s.find(tenantCollection, str(subject, "tenant_id"))
	if !found {
		s.refuseUnconfirmed(w, r, "the body names an instance whose tenant was deleted")
		return
	}
	tuples := s.collection(relationshipTupleCollection)
	key := tupleKey(str(body, "subject"), str(body, "relation"), str(body, "object"))
	if existing, exists := tuples[key]; exists {
		s.writeJSON(w, http.StatusOK, existing)
		return
	}
	tuple := s.newObject()
	tuple["subject"] = body["subject"]
	tuple["relation"] = body["relation"]
	tuple["object"] = body["object"]
	tuple["tenant"] = tenant["key"]
	tuple["subject_id"] = subject["id"]
	tuple["relation_id"] = relation["id"]
	tuple["object_id"] = object["id"]
	tuple["tenant_id"] = tenant["id"]
	tuples[key] = tuple
	s.writeJSON(w, http.StatusOK, tuple)
}

// listRelationshipTuples returns a page of the tuples that match each of the
// subject, relation and object filters the query has.
func (s *Server) listRelationshipTuples(w http.ResponseWriter, r *http.Request) {
	filters := []string{"subject", "relation", "object"}
	page, ok := s.listQuery(w, r, 100, filters...)
	if !ok {
		return
	}
	query := r.URL.Query()
	s.mu.Lock()
	defer s.mu.Unlock()
	var matching []map[string]any
	for _, tuple := range s.collection(relationshipTupleCollection) {
		matches := true
		for _, filter := range filters {
			if query.Has(filter) && query.Get(filter) != str(tuple, filter) {
				matches = false
			}
		}
		if matches {
			matching = append(matching, tuple)
		}
	}
	slices.SortFunc(matching, byID)
	for _, tuple := range matching {
		if s.tupleOrphaned(tuple) {
			s.refuseUnconfirmed(w, r, "the list holds a tuple whose relation, resource or "+
				"tenant was deleted")
			return
		}
	}
	s.writeJSON(w, http.StatusOK, page.of(matching))
}

func (s *Server) deleteRelationshipTuple(w http.ResponseWriter, r *http.Request) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "subject", "relation", "object") ||
		!s.tupleFieldsValid(w, body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, _, ok := s.tupleParts(w, r, body, false); !ok {
		return
	}
	tuples := s.collection(relationshipTupleCollection)
	key := tupleKey(str(body, "subject"), str(body, "relation"), str(body, "object"))
	tuple, exists := tuples[key]
	switch {
	case !exists:
		s.refuseUnconfirmed(w, r, "the body names a tuple that does not exist")
	case s.tupleOrphaned(tuple):
		s.refuseUnconfirmed(w, r, "the body names a tuple whose relation, resource or "+
			"tenant was deleted")
	default:
		delete(tuples, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

// tupleFieldsValid answers 422 and returns false unless the body's subject,
// relation and object are strings, and its subject and object are written
// resource:key.
func (s *Server) tupleFieldsValid(w http.ResponseWriter, body map[string]any) bool {
	for _, field := range []string{"subject", "relation", "object"} {
		value, ok := body[field].(string)
		resourceKey, instanceKey, cut := strings.Cut(value, ":")
		isInstance := field != "relation"
		if !ok || value == "" || isInstance && (!cut || resourceKey == "" || instanceKey == "") {
			s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
				"subject, relation and object are required, and subject and object are "+
					"written resource:key")
			return false
		}
	}
	return true
}

// tupleParts returns the subject and object instances and the relation that the
// body names. It writes a 404 and returns false when the relation is not one of
// the object's resource from the subject's resource, or an instance is missing.
// When creating, it refuses a missing instance instead, which the API creates; see
// RelationshipTuples. The caller holds s.mu and has checked the body with
// tupleFieldsValid.
func (s *Server) tupleParts(w http.ResponseWriter, r *http.Request, body map[string]any,
	creating bool,
) (subject, relation, object map[string]any, ok bool) {
	subjectResource, _, _ := strings.Cut(str(body, "subject"), ":")
	objectResource, _, _ := strings.Cut(str(body, "object"), ":")
	relation, found := s.collection(relationCollection)[childKey(objectResource,
		str(body, "relation"))]
	if !found || relation["subject_resource"] != subjectResource {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "relation "+str(body, "relation")+
			" from "+subjectResource+" to "+objectResource+" not found")
		return nil, nil, nil, false
	}
	instances := map[string]map[string]any{}
	for _, field := range []string{"subject", "object"} {
		resourceKey, key, _ := strings.Cut(str(body, field), ":")
		instance, found := s.collection(resourceInstanceCollection)[childKey(resourceKey, key)]
		switch {
		case !found && creating:
			s.refuseUnconfirmed(w, r, "the body names the instance "+str(body, field)+
				", which does not exist and which the API creates")
			return nil, nil, nil, false
		case !found:
			s.writeError(w, http.StatusNotFound, "NOT_FOUND",
				"resource instance "+str(body, field)+" not found")
			return nil, nil, nil, false
		}
		instances[field] = instance
	}
	return instances["subject"], relation, instances["object"], true
}

// tupleOrphaned reports whether the relation, the tenant, or an instance's
// resource of a stored tuple was deleted; see RelationshipTuples. The caller holds
// s.mu.
func (s *Server) tupleOrphaned(tuple map[string]any) bool {
	if !s.exists(relationCollection, str(tuple, "relation_id")) ||
		!s.exists(tenantCollection, str(tuple, "tenant_id")) {
		return true
	}
	for _, field := range []string{"subject_id", "object_id"} {
		instance, found := s.find(resourceInstanceCollection, str(tuple, field))
		if !found || s.resourceDeleted(instance) {
			return true
		}
	}
	return false
}

// deleteTuplesOf deletes the tuples whose subject or object is the instance
// written resource:key. The caller holds s.mu.
func (s *Server) deleteTuplesOf(instance string) {
	maps.DeleteFunc(s.collection(relationshipTupleCollection),
		func(_ string, tuple map[string]any) bool {
			return tuple["subject"] == instance || tuple["object"] == instance
		})
}
