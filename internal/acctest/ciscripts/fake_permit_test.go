//go:build linux

package ciscripts

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// fakeProject is the project the fake serves, and the project its scope answer names. A
// request for any other project is a 404, so a script that uses another project fails
// its test.
const fakeProject = "project-1"

// fakeProjectKey is the project-level key the fake accepts, as a bearer token. Any
// other key gets a 401.
const fakeProjectKey = "permit_key_project"

// fakeEnv is one environment the fake holds. createdAt is the created_at the API sends: a
// timestamp string as the API writes it, or nil.
type fakeEnv struct {
	id        string
	key       string
	createdAt any
	secret    string
}

// apiTime formats t the way the API writes created_at: an ISO 8601 timestamp with the
// offset of t, and no fractional seconds.
func apiTime(t time.Time) string {
	return t.Format("2006-01-02T15:04:05-07:00")
}

// fakePermit serves the routes of the Permit API that ci-acc-environment-create.sh sends:
// read the scope of the key, create an environment in a project, and read an environment's
// key. Its environments are
// kept in memory, and a test sets up the ones it needs with add before the scripts run.
type fakePermit struct {
	mu sync.Mutex
	// envs are the environments in creation order.
	envs   []fakeEnv
	nextID int
	// omitSecret leaves the secret out of the environment key's answer.
	omitSecret bool
	// keyStatus, when set, is the status of the environment key's answer in place of 200.
	keyStatus int
	// createStatus, when set, is the status of the create answer in place of 200.
	createStatus int
	// idValue, when set, is the ID of the created environment in place of the generated one.
	idValue string
	// answerKey, when set, is the key the create answer names in place of the one created.
	answerKey string
	// secretValue, when set, is the secret in the environment key's answer in place of the
	// generated one.
	secretValue string
	// scopeBody, when set, is the body of the scope answer in place of the project-level
	// one, and scopeStatus, when set, is its status in place of 200.
	scopeBody   string
	scopeStatus int
	server      *httptest.Server
}

// newFakePermit starts a fake that the test stops when it ends.
func newFakePermit(t *testing.T) *fakePermit {
	t.Helper()
	fake := &fakePermit{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/api-key/scope", fake.scope)
	mux.HandleFunc("POST /v2/projects/{project}/envs", fake.create)
	mux.HandleFunc("GET /v2/api-key/{project}/{env}", fake.envKey)
	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

// addLocked stores an environment with the created_at given and returns it. The caller
// holds f.mu.
func (f *fakePermit) addLocked(key string, createdAt any) fakeEnv {
	f.nextID++
	env := fakeEnv{
		id:        strconv.Itoa(f.nextID),
		key:       key,
		createdAt: createdAt,
		secret:    fmt.Sprintf("permit_key_secret_%d", f.nextID),
	}
	f.envs = append(f.envs, env)
	return env
}

// add stores an environment created age ago and returns its ID.
func (f *fakePermit) add(key string, age time.Duration) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addLocked(key, apiTime(time.Now().Add(-age).UTC())).id
}

// keys returns the keys of the environments the fake holds, in creation order.
func (f *fakePermit) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := []string{}
	for _, env := range f.envs {
		keys = append(keys, env.key)
	}
	return keys
}

// byKey returns the environment with the key and whether the fake holds one.
func (f *fakePermit) byKey(key string) (fakeEnv, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.indexLocked(key); i >= 0 {
		return f.envs[i], true
	}
	return fakeEnv{}, false
}

// indexLocked returns the index of the environment with the ID or the key, or -1. The
// caller holds f.mu.
func (f *fakePermit) indexLocked(ref string) int {
	for i, env := range f.envs {
		if env.id == ref || env.key == ref {
			return i
		}
	}
	return -1
}

// writeJSON answers with status and the JSON encoding of body.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// authorizedKey answers 401 and reports false unless the request carries fakeProjectKey.
func authorizedKey(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer "+fakeProjectKey {
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

// authorized answers as authorizedKey does, and 404 for a project other than fakeProject.
func authorized(w http.ResponseWriter, r *http.Request) bool {
	if !authorizedKey(w, r) {
		return false
	}
	if r.PathValue("project") != fakeProject {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "project not found"})
		return false
	}
	return true
}

// scope answers with the project-level scope of the key unless scopeBody or scopeStatus
// is set.
func (f *fakePermit) scope(w http.ResponseWriter, r *http.Request) {
	if !authorizedKey(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scopeStatus != 0 {
		writeJSON(w, f.scopeStatus, map[string]string{"detail": "scope refused"})
		return
	}
	if f.scopeBody != "" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, f.scopeBody)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"organization_id": "organization-1", "project_id": fakeProject, "environment_id": nil,
	})
}

func (f *fakePermit) create(w http.ResponseWriter, r *http.Request) {
	if !authorized(w, r) {
		return
	}
	var body struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": err.Error()})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.indexLocked(body.Key) >= 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"detail": "already exists"})
		return
	}
	env := f.addLocked(body.Key, apiTime(time.Now().UTC()))
	if f.idValue != "" {
		env.id = f.idValue
		f.envs[len(f.envs)-1].id = f.idValue
	}
	status := http.StatusOK
	if f.createStatus != 0 {
		status = f.createStatus
	}
	key := env.key
	if f.answerKey != "" {
		key = f.answerKey
	}
	writeJSON(w, status, map[string]any{"id": env.id, "key": key, "created_at": env.createdAt})
}

// envKey answers with the environment's own key: its ID and, unless omitSecret is set,
// its secret.
func (f *fakePermit) envKey(w http.ResponseWriter, r *http.Request) {
	if !authorized(w, r) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keyStatus != 0 {
		writeJSON(w, f.keyStatus, map[string]string{"detail": "key refused"})
		return
	}
	i := f.indexLocked(r.PathValue("env"))
	if i < 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "environment not found"})
		return
	}
	answer := map[string]any{"id": f.envs[i].id, "object_type": "env", "secret": nil}
	if !f.omitSecret {
		answer["secret"] = f.envs[i].secret
		if f.secretValue != "" {
			answer["secret"] = f.secretValue
		}
	}
	writeJSON(w, http.StatusOK, answer)
}
