package mockpermit

import (
	"net/http"
	"net/url"
	"testing"
)

const relationshipTuplesPath = factsPath + "/relationship_tuples"

// topIsParentOfMemo is the tuple that says the top folder is the parent of the memo.
const topIsParentOfMemo = `{"subject": "folder:top", "relation": "parent",
	"object": "document:memo"}`

// newTupleFixture returns a mock with the folder and document resources (IDs 1 and
// 2), the acme and beta tenants (3 and 4), the parent relation from folders to
// documents (5), the top folder and the memo document of acme (6 and 7), and the
// draft document of beta (8).
func newTupleFixture(t *testing.T, tb testing.TB) *Server {
	t.Helper()
	m := New(tb, Resources, Tenants, ResourceRelations, ResourceInstances, RelationshipTuples)
	for _, resource := range []string{"folder", "document"} {
		send(t, m, http.MethodPost, resourcesPath, `{"key": "`+resource+`", "name": "R",
			"actions": {}}`, http.StatusOK)
	}
	for _, tenant := range []string{"acme", "beta"} {
		send(t, m, http.MethodPost, tenantsPath, `{"key": "`+tenant+`", "name": "T"}`,
			http.StatusOK)
	}
	send(t, m, http.MethodPost, resourcesPath+"/document/relations",
		`{"key": "parent", "name": "Parent", "subject_resource": "folder"}`, http.StatusOK)
	for _, instance := range []string{
		`{"key": "top", "resource": "folder", "tenant": "acme"}`,
		`{"key": "memo", "resource": "document", "tenant": "acme"}`,
		`{"key": "draft", "resource": "document", "tenant": "beta"}`,
	} {
		send(t, m, http.MethodPost, resourceInstancesPath, instance, http.StatusOK)
	}
	return m
}

// tupleQuery returns the list path with the query in values.
func tupleQuery(values url.Values) string {
	return relationshipTuplesPath + "?" + values.Encode()
}

// TestRelationshipTupleState checks that a tuple is created with the tenant of its
// instances, that a POST of a tuple that exists answers with it, that the list
// filters by subject, relation and object and pages, and that a delete removes it,
// as the API does.
func TestRelationshipTupleState(t *testing.T) {
	m := newTupleFixture(t, t)

	created := send(t, m, http.MethodPost, relationshipTuplesPath, topIsParentOfMemo,
		http.StatusOK)

	wantTuple := `{
		"id": "` + ObjectID(9) + `", "subject": "folder:top", "relation": "parent",
		"object": "document:memo", "tenant": "acme",
		"subject_id": "` + ObjectID(6) + `", "relation_id": "` + ObjectID(5) + `",
		"object_id": "` + ObjectID(7) + `", "tenant_id": "` + ObjectID(3) + `",
		"organization_id": "` + OrganizationID + `", "project_id": "` + ProjectID + `",
		"environment_id": "` + EnvironmentID + `",
		"created_at": "` + timestamp + `", "updated_at": "` + timestamp + `"
	}`
	wantFields(t, created, wantTuple)
	again := send(t, m, http.MethodPost, relationshipTuplesPath, `{"subject": "folder:top",
		"relation": "parent", "object": "document:memo", "tenant": "acme"}`, http.StatusOK)
	wantFields(t, again, wantTuple)
	send(t, m, http.MethodPost, resourceInstancesPath,
		`{"key": "notes", "resource": "document", "tenant": "acme"}`, http.StatusOK)
	send(t, m, http.MethodPost, relationshipTuplesPath, `{"subject": "folder:top",
		"relation": "parent", "object": "document:notes", "tenant": null}`, http.StatusOK)
	wantStoredKeys(t, m, "relations/document:parent",
		"relationship_tuples/document:memo#parent@folder:top",
		"relationship_tuples/document:notes#parent@folder:top",
		"resource_instances/document:draft", "resource_instances/document:memo",
		"resource_instances/document:notes", "resource_instances/folder:top",
		"resources/document", "resources/folder", "tenants/acme", "tenants/beta")

	list := sendForList(t, m, tupleQuery(url.Values{
		"subject": {"folder:top"}, "relation": {"parent"}, "object": {"document:memo"},
	}), http.StatusOK)
	if len(list) != 1 {
		t.Fatalf("the filtered list holds %d tuples, want 1", len(list))
	}
	listed, ok := list[0].(map[string]any)
	if !ok {
		t.Fatalf("the filtered list holds %v, want a tuple", list[0])
	}
	wantFields(t, listed, wantTuple)
	wantIDs(t, sendForList(t, m, relationshipTuplesPath, http.StatusOK),
		ObjectID(9), ObjectID(11))
	wantIDs(t, sendForList(t, m, tupleQuery(url.Values{"page": {"2"}, "per_page": {"1"}}),
		http.StatusOK), ObjectID(11))
	wantIDs(t, sendForList(t, m, tupleQuery(url.Values{"object": {"document:draft"}}),
		http.StatusOK))
	wantIDs(t, sendForList(t, m, tupleQuery(url.Values{"relation": {"child"}}),
		http.StatusOK))
	wantIDs(t, sendForList(t, m, tupleQuery(url.Values{"subject": {"folder:other"}}),
		http.StatusOK))

	send(t, m, http.MethodDelete, relationshipTuplesPath, topIsParentOfMemo,
		http.StatusNoContent)

	wantIDs(t, sendForList(t, m, relationshipTuplesPath, http.StatusOK), ObjectID(11))
	send(t, m, http.MethodDelete, relationshipTuplesPath, `{"subject": "folder:gone",
		"relation": "parent", "object": "document:memo"}`, http.StatusNotFound)
	send(t, m, http.MethodDelete, relationshipTuplesPath, `{"subject": "folder:top",
		"relation": "parent", "object": "document:gone"}`, http.StatusNotFound)
	send(t, m, http.MethodDelete, relationshipTuplesPath, `{"subject": "folder:top",
		"relation": "child", "object": "document:memo"}`, http.StatusNotFound)
}

// TestRelationshipTupleIgnoresTheBodyTenant checks that a create whose instances
// exist takes their tenant whatever tenant the body names, another tenant's key or
// a tenant ID, as the API documents.
func TestRelationshipTupleIgnoresTheBodyTenant(t *testing.T) {
	for _, tenant := range []string{"beta", ObjectID(3)} {
		t.Run(tenant, func(t *testing.T) {
			m := newTupleFixture(t, t)

			created := send(t, m, http.MethodPost, relationshipTuplesPath,
				`{"subject": "folder:top", "relation": "parent", "object": "document:memo",
				"tenant": "`+tenant+`"}`, http.StatusOK)

			wantFields(t, created, `{"tenant": "acme", "tenant_id": "`+ObjectID(3)+`"}`)
		})
	}
}

// TestRelationshipTupleGoesWithItsInstance checks that deleting an instance, through
// the API or as a change outside Terraform, deletes the tuples it is in.
func TestRelationshipTupleGoesWithItsInstance(t *testing.T) {
	for _, tt := range []struct {
		name   string
		delete func(m *Server)
	}{
		{"by request", func(m *Server) {
			send(t, m, http.MethodDelete, resourceInstancesPath+"/folder:top", "",
				http.StatusNoContent)
		}},
		{"outside Terraform", func(m *Server) {
			m.DeleteStored("resource_instances/document:memo")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newTupleFixture(t, t)
			send(t, m, http.MethodPost, relationshipTuplesPath, topIsParentOfMemo,
				http.StatusOK)

			tt.delete(m)

			wantIDs(t, sendForList(t, m, relationshipTuplesPath, http.StatusOK))
			for _, stored := range m.StoredKeys() {
				if stored == "relationship_tuples/document:memo#parent@folder:top" {
					t.Errorf("the mock still holds the tuple of the deleted instance")
				}
			}
		})
	}
}

// TestRelationshipTupleRejectedRequests checks that the fake answers a request the
// API rejects with the API's status and changes nothing, and that it fails the test
// on a request whose effect on the API is unconfirmed.
func TestRelationshipTupleRejectedRequests(t *testing.T) {
	tests := []struct {
		name, method, body string
		wantStatus         int
		// unconfirmed is in the test error of a request the fake refuses.
		unconfirmed string
	}{
		{name: "create without a relation", method: http.MethodPost,
			body:       `{"subject": "folder:top", "object": "document:memo"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a subject that is not resource:key", method: http.MethodPost,
			body:       `{"subject": "top", "relation": "parent", "object": "document:memo"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an object without a key", method: http.MethodPost,
			body:       `{"subject": "folder:top", "relation": "parent", "object": "document:"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a relation that is not a string", method: http.MethodPost,
			body:       `{"subject": "folder:top", "relation": 1, "object": "document:memo"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with a tenant that is not a string", method: http.MethodPost,
			body: `{"subject": "folder:top", "relation": "parent", "object": "document:memo",
				"tenant": 1}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with an unknown field", method: http.MethodPost,
			body: `{"subject": "folder:top", "relation": "parent", "object": "document:memo",
				"id": "x"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "create with instances of two tenants", method: http.MethodPost,
			body: `{"subject": "folder:top", "relation": "parent",
				"object": "document:draft"}`,
			wantStatus: http.StatusBadRequest},
		{name: "create with an unknown relation", method: http.MethodPost,
			body:       `{"subject": "folder:top", "relation": "child", "object": "document:memo"}`,
			wantStatus: http.StatusNotFound},
		{name: "create with the relation the wrong way round", method: http.MethodPost,
			body:       `{"subject": "document:memo", "relation": "parent", "object": "folder:top"}`,
			wantStatus: http.StatusNotFound},
		{name: "create with an instance that does not exist", method: http.MethodPost,
			body: `{"subject": "folder:new", "relation": "parent", "object": "document:memo",
				"tenant": "acme"}`,
			wantStatus: http.StatusNotImplemented, unconfirmed: "which the API creates"},
		{name: "delete with an unknown field", method: http.MethodDelete,
			body: `{"subject": "folder:top", "relation": "parent", "object": "document:memo",
				"tenant": "acme"}`,
			wantStatus: http.StatusUnprocessableEntity},
		{name: "delete a tuple that does not exist", method: http.MethodDelete,
			body: `{"subject": "folder:top", "relation": "parent",
				"object": "document:draft"}`,
			wantStatus: http.StatusNotImplemented, unconfirmed: "does not exist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &errorRecorder{TB: t}
			m := newTupleFixture(t, rec)
			send(t, m, http.MethodPost, relationshipTuplesPath, topIsParentOfMemo,
				http.StatusOK)
			before := m.StoredKeys()

			send(t, m, tt.method, relationshipTuplesPath, tt.body, tt.wantStatus)

			if tt.unconfirmed != "" {
				wantUnconfirmed(t, rec, tt.unconfirmed)
			} else if got := rec.take(); len(got) != 0 {
				t.Errorf("test errors = %q, want none for a request the API rejects", got)
			}
			wantStoredKeys(t, m, before...)
		})
	}
}

// TestRelationshipTupleWithoutItsRelation checks that the fake fails the test on a
// list or delete of a tuple whose relation, resource or tenant was deleted, since
// whether the API deletes the tuple with them is unconfirmed.
func TestRelationshipTupleWithoutItsRelation(t *testing.T) {
	for _, tt := range []struct {
		name string
		gone string
	}{
		{"relation", "relations/document:parent"},
		{"tenant", "tenants/acme"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			t.Run(tt.name+" "+method, func(t *testing.T) {
				rec := &errorRecorder{TB: t}
				m := newTupleFixture(t, rec)
				send(t, m, http.MethodPost, relationshipTuplesPath, topIsParentOfMemo,
					http.StatusOK)
				m.DeleteStored(tt.gone)

				body := ""
				if method == http.MethodDelete {
					body = topIsParentOfMemo
					// The relation's 404 comes before the tuple is looked at.
					if tt.name == "relation" {
						send(t, m, method, relationshipTuplesPath, body, http.StatusNotFound)
						return
					}
				}
				send(t, m, method, relationshipTuplesPath, body, http.StatusNotImplemented)
				wantUnconfirmed(t, rec, "was deleted")
			})
		}
	}
}
