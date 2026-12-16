// Package mockpermit is a stateful fake of the Permit API for offline provider
// tests. It serves only the routes a test asks for, keeps the objects the provider
// creates in memory, and records every request so a test can assert what went over
// the wire. A request to a route the fake does not serve, or with an empty or dot
// path segment, fails the test. So does a request whose effect on the real API is
// unconfirmed, such as a resource PATCH that leaves out an action: the fake does
// not guess.
package mockpermit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The API key the provider sends and the scope the fake reports for it, with IDs
// in the API's form (see ObjectID). The SDK asks for the scope before its first
// call and puts the project and environment IDs into every later path. The fake
// keeps every object in this project and environment, whatever the key's level
// (see SetKeyLevel), and takes them in a path by key or ID, as the API does.
const (
	APIKey         = "mockpermit-test-key"
	OrganizationID = "0000000000004000a000000000000001"
	ProjectID      = "0000000000004000a000000000000002"
	EnvironmentID  = "0000000000004000a000000000000003"
	ProjectKey     = "mockpermit-project"
	EnvironmentKey = "mockpermit-environment"
)

// KeyLevel is the level of the API key whose scope the fake reports: the
// environment, the project or the organization it belongs to.
type KeyLevel int

const (
	// EnvironmentLevel is the level of a key of the environment EnvironmentID, the
	// level of the fake's key unless SetKeyLevel changes it.
	EnvironmentLevel KeyLevel = iota
	// ProjectLevel is the level of a key of the project ProjectID.
	ProjectLevel
	// OrganizationLevel is the level of a key of the organization OrganizationID.
	OrganizationLevel
)

// timestamp is the creation, update and last-action time of every object, so
// responses do not change between runs.
const timestamp = "2026-01-01T00:00:00Z"

// scopePath is where the SDK asks for the API key's scope.
const scopePath = "/v2/api-key/scope"

// Request is one HTTP request the fake received.
type Request struct {
	Method   string
	Path     string
	RawQuery string
	Header   http.Header
	Body     []byte
}

// CheckJSONBody returns an error unless the request body is the same JSON value as
// want. Object key order and whitespace do not matter; missing, extra or changed
// fields do. Numbers compare as written, so an integer beyond 2^53 that was rounded
// on the way does not match.
func (r Request) CheckJSONBody(want string) error {
	gotValue, err := decodeJSON(r.Body)
	if err != nil {
		return fmt.Errorf("%s %s: request body %q is not JSON: %w", r.Method, r.Path, r.Body, err)
	}
	wantValue, err := decodeJSON([]byte(want))
	if err != nil {
		return fmt.Errorf("want %q is not JSON: %w", want, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		return fmt.Errorf("%s %s: request body = %s, want %s",
			r.Method, r.Path, compactJSON(gotValue), compactJSON(wantValue))
	}
	return nil
}

// decodeJSON decodes data, which holds one JSON value, keeping each number as the
// json.Number it was written as.
func decodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data after the JSON value")
	}
	return value, nil
}

// compactJSON writes a decoded JSON value on one line with sorted object keys, so
// two bodies in an error message line up.
func compactJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%#v (not encodable: %v)", value, err)
	}
	return string(encoded)
}

// route is one API operation the fake serves. The pattern is an http.ServeMux
// pattern with a method, written with the path parameter names the SDK uses. The
// operation is the permit-golang call that sends the request, written as
// Group.Method on the client's Api, such as "Resources.Create", or, for a request
// the provider builds itself and sends through apiclient, "<pkg>.<function> (HTTP)"
// after the provider package and function that build it. The coverage tests check each
// operation against the SDK, or the provider function, and against the provider's
// call sites. Two operations that send the same request, such as the SDK's
// Users.AssignRole and Users.AssignResourceRole, are two routes with the same
// pattern and handler, and the fake serves the pattern once.
type route struct {
	pattern   string
	operation string
	handle    func(s *Server, w http.ResponseWriter, r *http.Request)
}

// Routes is a set of operations to pass to New, one set per Permit object type.
type Routes []route

// Server is a running fake Permit API.
type Server struct {
	// URL is the base URL of the fake, without a trailing slash.
	URL string

	t        testing.TB
	mu       sync.Mutex
	requests []Request
	hits     map[string]int
	// objects maps a collection name to its objects by key.
	objects map[string]map[string]map[string]any
	lastID  int
	// faults are the requests FailRequests answers with an error.
	faults []*fault
	// maskProxySecrets is set by MaskProxyConfigSecrets.
	maskProxySecrets bool
	// muxes route the requests to the routes the fake serves, which handle adds.
	muxes []*http.ServeMux
	// keyLevel is the level of the API key whose scope the fake reports.
	keyLevel KeyLevel
	// deletedEnvironmentKeys maps "project ID:environment key" to the ID of the
	// environment with that key that Environments deleted; see Environments.
	deletedEnvironmentKeys map[string]string
	// emailTemplates holds the email templates a POST has updated, by template type.
	// They are kept apart from objects, so StoredKeys and CheckEmpty do not count
	// them: the API has no delete for a template, so one a destroy leaves behind is
	// not a leak. See EmailTemplates.
	emailTemplates map[string]map[string]any
}

// New starts a fake Permit API that serves the API key scope and the given route
// sets, and points the provider at it by setting PERMITIO_API_URL and
// PERMITIO_API_KEY for the rest of the test. It sets PERMITIO_PROJECT and
// PERMITIO_ENVIRONMENT to "", which the provider takes as unset, so that the
// shell's values do not reach the provider. Because it sets environment variables,
// a test that calls New cannot run in parallel. The server stops when the test
// ends.
func New(t testing.TB, sets ...Routes) *Server {
	t.Helper()
	s := &Server{
		t:                      t,
		hits:                   map[string]int{},
		objects:                map[string]map[string]map[string]any{},
		deletedEnvironmentKeys: map[string]string{},
	}
	// The SDK asks for the scope on its own, so this route names no operation.
	s.handle(route{pattern: "GET " + scopePath, handle: (*Server).getAPIKeyScope})
	for _, set := range sets {
		for _, rt := range set {
			s.handle(rt)
		}
	}
	srv := httptest.NewServer(s.recordRequests(http.HandlerFunc(s.route)))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	t.Setenv("PERMITIO_API_URL", srv.URL)
	t.Setenv("PERMITIO_API_KEY", APIKey)
	t.Setenv("PERMITIO_PROJECT", "")
	t.Setenv("PERMITIO_ENVIRONMENT", "")
	return s
}

// Requests returns the requests received so far with this method and path, oldest
// first.
func (s *Server) Requests(method, urlPath string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var matching []Request
	for _, r := range s.requests {
		if r.Method == method && r.Path == urlPath {
			matching = append(matching, r)
		}
	}
	return matching
}

// RequestsUnder returns the requests received so far with this method and a path
// that starts with prefix, oldest first.
func (s *Server) RequestsUnder(method, prefix string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var matching []Request
	for _, r := range s.requests {
		if r.Method == method && strings.HasPrefix(r.Path, prefix) {
			matching = append(matching, r)
		}
	}
	return matching
}

// AssertAllRoutesHit fails the test for every route the fake serves that received
// no request, so a test cannot pass without exercising the operations it set up.
func (s *Server) AssertAllRoutesHit() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var unhit []string
	for pattern, hits := range s.hits {
		if hits == 0 {
			unhit = append(unhit, pattern)
		}
	}
	if len(unhit) > 0 {
		slices.Sort(unhit)
		s.t.Errorf("mockpermit: routes never called: %q", unhit)
	}
}

// AssertRoutesHit fails the test for every route in sets that received no request.
// A test that also serves the route sets of objects it only depends on, such as
// the resource a resource set is on, names the sets it exercises here, so it does
// not have to change the other objects just to call their routes. It fails the
// test when sets has no routes or names a route the fake does not serve.
func (s *Server) AssertRoutesHit(sets ...Routes) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var unhit, unserved []string
	checked := 0
	for _, set := range sets {
		for _, rt := range set {
			checked++
			hits, served := s.hits[rt.pattern]
			switch {
			case !served:
				unserved = append(unserved, rt.pattern)
			case hits == 0:
				unhit = append(unhit, rt.pattern)
			}
		}
	}
	if checked == 0 {
		s.t.Errorf("mockpermit: AssertRoutesHit was given no routes to check")
	}
	if len(unserved) > 0 {
		slices.Sort(unserved)
		s.t.Errorf("mockpermit: AssertRoutesHit names routes the mock does not serve: %q; "+
			"pass their route sets to New", unserved)
	}
	if len(unhit) > 0 {
		slices.Sort(unhit)
		s.t.Errorf("mockpermit: routes never called: %q", unhit)
	}
}

// StoredKeys returns "collection/key" for every object the fake holds, sorted. It
// is empty after a destroy that removed everything the test created.
func (s *Server) StoredKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for collection, objects := range s.objects {
		for key := range objects {
			keys = append(keys, collection+"/"+key)
		}
	}
	slices.Sort(keys)
	return keys
}

// DeleteStored removes objects from the fake the way a change outside Terraform
// would, each written "collection/key" as StoredKeys lists it. A resource, a
// resource instance, a resource role or a group goes with what the API deletes
// with it, as on a DELETE request; see Resources, ResourceInstances,
// ResourceRoles and Groups. It
// fails the test when it is given nothing or an object that is not stored, so a
// test cannot pass by deleting nothing.
func (s *Server) DeleteStored(stored ...string) {
	s.t.Helper()
	if len(stored) == 0 {
		s.t.Errorf("mockpermit: DeleteStored was given nothing to delete")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range stored {
		collection, key, _ := strings.Cut(name, "/")
		object, ok := s.objects[collection][key]
		switch {
		case !ok:
			s.t.Errorf("mockpermit: DeleteStored: %s is not stored", name)
		case collection == resourceCollection:
			s.deleteResourceData(object)
		case collection == resourceInstanceCollection:
			s.deleteInstance(object)
		case collection == resourceRoleCollection:
			s.deleteResourceRole(key)
		case collection == groupCollection:
			s.deleteGroupData(key, object)
		default:
			delete(s.objects[collection], key)
		}
	}
}

// SetStored sets fields of a stored object the way a change outside Terraform
// would, such as a description edited in the Permit UI. stored is written
// "collection/key" as StoredKeys lists it. It fails the test when it is given no
// fields or an object that is not stored, so a test cannot pass by changing
// nothing.
func (s *Server) SetStored(stored string, fields map[string]any) {
	s.t.Helper()
	if len(fields) == 0 {
		s.t.Errorf("mockpermit: SetStored was given no fields to set on %s", stored)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	collection, key, _ := strings.Cut(stored, "/")
	object, ok := s.objects[collection][key]
	if !ok {
		s.t.Errorf("mockpermit: SetStored: %s is not stored", stored)
		return
	}
	maps.Copy(object, fields)
}

// handle adds rt to the first of s.muxes that holds no pattern it conflicts with,
// or else to a new mux. The API serves patterns that http.ServeMux does not take
// together, such as GET .../groups/{group_instance_key}/roles and GET
// .../groups/direct/{group_instance_key}: both match .../groups/direct/roles and
// neither is more specific.
func (s *Server) handle(rt route) {
	if _, served := s.hits[rt.pattern]; served {
		return
	}
	s.hits[rt.pattern] = 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[rt.pattern]++
		s.mu.Unlock()
		if !s.inScope(w, r) {
			return
		}
		rt.handle(s, w, r)
	}
	for _, mux := range s.muxes {
		if register(mux, rt.pattern, handler) {
			return
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc(rt.pattern, handler)
	s.muxes = append(s.muxes, mux)
}

// register adds handler to mux for pattern, and reports false instead when mux
// holds a pattern that pattern conflicts with, for which http.ServeMux panics.
func register(mux *http.ServeMux, pattern string, handler http.HandlerFunc) (registered bool) {
	defer func() {
		if recover() != nil {
			registered = false
		}
	}()
	mux.HandleFunc(pattern, handler)
	return true
}

// route serves r with the first of s.muxes that has a route for it.
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	for _, mux := range s.muxes {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
	}
	s.unknownRoute(w, r)
}

// recordRequests records every request, then checks its API key and that its path
// is in canonical form before passing it on to the route table.
func (s *Server) recordRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			s.t.Errorf("mockpermit: %s %s: reading the request body: %v", r.Method, r.URL.Path, err)
			s.writeError(w, http.StatusBadRequest, "BAD_REQUEST", "unreadable request body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		s.mu.Lock()
		s.requests = append(s.requests, Request{
			Method:   r.Method,
			Path:     r.URL.Path,
			RawQuery: r.URL.RawQuery,
			Header:   r.Header.Clone(),
			Body:     body,
		})
		s.mu.Unlock()

		if got, want := r.Header.Get("Authorization"), "Bearer "+APIKey; got != want {
			s.t.Errorf("mockpermit: %s %s: Authorization header = %q, want %q",
				r.Method, r.URL.Path, got, want)
			s.writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid API key")
			return
		}
		if escaped := r.URL.EscapedPath(); escaped != cleanPath(escaped) {
			s.t.Errorf("mockpermit: %s %s: the path has an empty or dot segment, usually an "+
				"empty key or ID in the path", r.Method, escaped)
			s.writeError(w, http.StatusBadRequest, "BAD_REQUEST", "path is not canonical")
			return
		}
		if s.failRequest(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// cleanPath returns p the way http.ServeMux cleans a path before routing it. The
// mux answers a path that cleaning changes with a redirect to the cleaned path, so
// without a check first, .../tenants//users would be served as .../tenants/users.
func cleanPath(p string) string {
	cleaned := path.Clean(p)
	if strings.HasSuffix(p, "/") && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned
}

func (s *Server) unknownRoute(w http.ResponseWriter, r *http.Request) {
	s.t.Errorf("mockpermit: no route for %s %s; add it to the mock's route table if the "+
		"provider should call it", r.Method, r.URL.Path)
	s.writeError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED", "no route in mockpermit")
}

// inScope fails the test when a path names a project or environment other than the
// one the fake keeps its objects in, by its ID or key.
func (s *Server) inScope(w http.ResponseWriter, r *http.Request) bool {
	for name, want := range map[string][2]string{
		"proj_id": {ProjectID, ProjectKey}, "env_id": {EnvironmentID, EnvironmentKey},
	} {
		if got := r.PathValue(name); got != "" && got != want[0] && got != want[1] {
			s.t.Errorf("mockpermit: %s %s: %s = %q, want %q or %q",
				r.Method, r.URL.Path, name, got, want[0], want[1])
			s.writeError(w, http.StatusNotFound, "NOT_FOUND", name+" not found")
			return false
		}
	}
	return true
}

// SetKeyLevel makes the fake report the scope of an API key of level from now on.
// The scope of a project-level key has no environment, and that of an
// organization-level key neither a project nor an environment, as the API sends
// them: null. The objects stay in ProjectID and EnvironmentID, so a provider with
// such a key must name them in its project and environment arguments, and the test
// must serve ScopeLookups.
func (s *Server) SetKeyLevel(level KeyLevel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keyLevel = level
}

func (s *Server) getAPIKeyScope(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	level := s.keyLevel
	s.mu.Unlock()
	scope := map[string]any{
		"organization_id": OrganizationID,
		"project_id":      ProjectID,
		"environment_id":  EnvironmentID,
	}
	if level != EnvironmentLevel {
		scope["environment_id"] = nil
	}
	if level == OrganizationLevel {
		scope["project_id"] = nil
	}
	s.writeJSON(w, http.StatusOK, scope)
}

// decodeObject reads the request body as a JSON object. It keeps each number as
// the json.Number the request wrote, so the fake stores and answers an integer
// beyond 2^53 with the digits it was sent instead of rounding it to a float64. On
// failure it fails the test, answers 422 like the API does, and returns false.
func (s *Server) decodeObject(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	var object map[string]any
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	err := decoder.Decode(&object)
	if err == nil && object == nil {
		err = errors.New("the body is null")
	}
	if err != nil {
		s.t.Errorf("mockpermit: %s %s: request body is not a JSON object: %v",
			r.Method, r.URL.Path, err)
		s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
			"request body is not a JSON object")
		return nil, false
	}
	return object, true
}

// knownFieldsOnly answers 422 and returns false when the request body has a field
// that is not in known. The API's request models allow no other fields, and it
// rejects a body with one the same way.
func (s *Server) knownFieldsOnly(w http.ResponseWriter, body map[string]any,
	known ...string,
) bool {
	var unknown []string
	for field := range body {
		if !slices.Contains(known, field) {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) == 0 {
		return true
	}
	slices.Sort(unknown)
	s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
		fmt.Sprintf("unknown fields %q", unknown))
	return false
}

// objectIfGiven answers 422 and returns false when the request body has the field
// and it is not a JSON object.
func (s *Server) objectIfGiven(w http.ResponseWriter, body map[string]any, field string) bool {
	if _, given := body[field]; !given {
		return true
	}
	if _, ok := body[field].(map[string]any); ok {
		return true
	}
	s.writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY",
		field+" is not an object")
	return false
}

// objectOrNullIfGiven answers 422 and returns false when the request body has the
// field and it is neither a JSON object nor null.
func (s *Server) objectOrNullIfGiven(w http.ResponseWriter, body map[string]any,
	field string,
) bool {
	if body[field] == nil {
		return true
	}
	return s.objectIfGiven(w, body, field)
}

// unmodelledFieldsUnset fails the test, answers 501 and returns false when the
// request body sets one of fields, which its request model has but the fake does
// not model; see refuseUnconfirmed.
func (s *Server) unmodelledFieldsUnset(w http.ResponseWriter, r *http.Request,
	body map[string]any, fields ...string,
) bool {
	for _, field := range fields {
		if _, given := body[field]; given {
			s.refuseUnconfirmed(w, r, "the body sets "+field)
			return false
		}
	}
	return true
}

// refuseUnconfirmed fails the test and answers 501 for a request whose effect on
// the API is unconfirmed, so that the fake does not guess it. what says what the
// request does.
func (s *Server) refuseUnconfirmed(w http.ResponseWriter, r *http.Request, what string) {
	s.t.Errorf("mockpermit: %s %s: %s, and what the API does then is unconfirmed, so the "+
		"fake does not model it", r.Method, r.URL.Path, what)
	s.writeError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED", "not modelled in mockpermit")
}

// collection returns the objects stored under name by key, creating the collection
// on first use. The caller holds s.mu.
func (s *Server) collection(name string) map[string]map[string]any {
	objects, ok := s.objects[name]
	if !ok {
		objects = map[string]map[string]any{}
		s.objects[name] = objects
	}
	return objects
}

// ObjectID returns the ID that the fake gives the nth object it creates. Nested
// objects, such as a resource's actions, get IDs too. Like every ID the Permit API
// sends, it is a UUID written as 32 lower-case hex digits, without dashes; the
// fake takes it with dashes too, as the API does (see sameID).
func ObjectID(n int) string {
	return fmt.Sprintf("00000000000040008000%012d", n)
}

// newID returns a fresh object ID. The caller holds s.mu.
func (s *Server) newID() string {
	s.lastID++
	return ObjectID(s.lastID)
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		s.t.Errorf("mockpermit: writing a %d response: %v", status, err)
	}
}

// writeError answers with a body shaped like the Permit API's error body.
func (s *Server) writeError(w http.ResponseWriter, status int, code, message string) {
	s.writeJSON(w, status, map[string]string{
		"error_code": code,
		"title":      http.StatusText(status),
		"message":    message,
	})
}
