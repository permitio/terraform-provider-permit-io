package mockpermit

import (
	"maps"
	"net/http"
	"slices"
)

const (
	groupLinkCollection  = "group_links"
	groupChildPattern    = "/v2/schema/{proj_id}/{env_id}/groups/{group_instance_key}/assign_group"
	groupChildrenPattern = "/v2/schema/{proj_id}/{env_id}/groups/{group_instance_key}/children"
)

// GroupNesting serves the group nesting requests that permitio_group_nesting sends
// itself through apiclient: make a group the child of the group in the path, undo
// it, and list the group's children a page at a time. Both groups must have been
// created through Groups or added with AddGroup. The path names the parent and the
// body's group_instance_key the child, each as findGroup does. The fake stores a
// link under the two groups' stored keys and answers 409 to a link that exists, as
// the API does. It fails the test, rather than guess, on a link of a group to
// itself or to a group of another tenant, on a child that does not exist, and on
// the removal of a link that does not exist. The members of a parent, whom the API
// makes members of its children, are not listed among the children's users; see
// GroupMembers.
var GroupNesting = Routes{
	{"PUT " + groupChildPattern, "groups.addChild (HTTP)", (*Server).addGroupChild},
	{"DELETE " + groupChildPattern, "groups.removeChild (HTTP)", (*Server).removeGroupChild},
	{"GET " + groupChildrenPattern, "groups.findChild (HTTP)", (*Server).listGroupChildren},
}

func (s *Server) addGroupChild(w http.ResponseWriter, r *http.Request) {
	s.withGroupLink(w, r, func(parent map[string]any, link groupLink) {
		links := s.collection(groupLinkCollection)
		if _, exists := links[link.storedKey()]; exists {
			s.writeError(w, http.StatusConflict, "DUPLICATE_ENTITY",
				"the group is already a child of this group")
			return
		}
		links[link.storedKey()] = map[string]any{"parent": link.parent, "child": link.child}
		s.writeJSON(w, http.StatusOK, groupAnswer(parent))
	})
}

func (s *Server) removeGroupChild(w http.ResponseWriter, r *http.Request) {
	s.withGroupLink(w, r, func(_ map[string]any, link groupLink) {
		links := s.collection(groupLinkCollection)
		if _, exists := links[link.storedKey()]; !exists {
			s.refuseUnconfirmed(w, r, "the group is not a child of this group")
			return
		}
		delete(links, link.storedKey())
		w.WriteHeader(http.StatusNoContent)
	})
}

// groupLink is a link between two groups, each named by the key the fake stores
// it under.
type groupLink struct {
	parent, child string
}

// storedKey returns the key the fake stores the link under.
func (l groupLink) storedKey() string {
	return childKey(l.parent, l.child)
}

// withGroupLink reads a GroupAssignment body and resolves the parent group in the
// path and the child group in the body. It then calls do, holding s.mu, with the
// parent and the link. It writes an error instead when the body is not a
// GroupAssignment or the parent does not exist, and fails the test on a link the
// fake does not model; see GroupNesting.
func (s *Server) withGroupLink(w http.ResponseWriter, r *http.Request,
	do func(parent map[string]any, link groupLink),
) {
	body, ok := s.decodeObject(w, r)
	if !ok || !s.knownFieldsOnly(w, body, "group_instance_key") {
		return
	}
	childIdent := str(body, "group_instance_key")
	if childIdent == "" {
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"group_instance_key is required")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	parentKey, parent, ok := s.findGroup(r.PathValue("group_instance_key"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "group not found")
		return
	}
	childStored, child, ok := s.findGroup(childIdent)
	switch {
	case !ok:
		s.refuseUnconfirmed(w, r, "the child group "+childIdent+" does not exist")
	case childStored == parentKey:
		s.refuseUnconfirmed(w, r, "the body names the group in the path")
	case child["group_tenant"] != parent["group_tenant"]:
		s.refuseUnconfirmed(w, r, "the two groups are in different tenants")
	default:
		do(parent, groupLink{parent: parentKey, child: childStored})
	}
}

// listGroupChildren returns a page of the children of the group in the path, in
// the order they were created, with the total count.
func (s *Server) listGroupChildren(w http.ResponseWriter, r *http.Request) {
	page, ok := s.listQuery(w, r, 100)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	parentKey, _, ok := s.findGroup(r.PathValue("group_instance_key"))
	if !ok {
		s.writeError(w, http.StatusNotFound, "NOT_FOUND", "group not found")
		return
	}
	groups := s.collection(groupCollection)
	children := []map[string]any{}
	for _, link := range s.collection(groupLinkCollection) {
		if link["parent"] == parentKey {
			children = append(children, maps.Clone(groups[str(link, "child")]))
		}
	}
	slices.SortFunc(children, byID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"data":        page.of(children),
		"total_count": len(children),
		"page_count":  page.count(children),
	})
}
