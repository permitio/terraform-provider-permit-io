package mockpermit

import (
	"net/http"
	"strings"
	"testing"
)

const (
	policyReposPath      = "/v2/projects/" + ProjectID + "/repos"
	otherPolicyReposPath = "/v2/projects/" + OtherProjectKey + "/repos"
	// policyRepoBody is the body of a repository with every field the API takes.
	policyRepoBody = `{"key": "policies", "url": "git@github.com:acme/policies.git",
		"main_branch_name": "release", "activate_when_validated": true,
		"credentials": {"auth_type": "ssh", "username": "git",
			"private_key": "-----BEGIN KEY-----", "public_key": "ssh-ed25519 AAAA"}}`
)

// TestPolicyRepoState creates repositories in the fake's project, by its ID, and
// in the other project, by its key, reads them by key and by ID in either form of
// their project, and deletes them: the key of a repository of the project is
// refused, another project may have one with the same key, every answer masks the
// private key, an unknown project is not found, and a repository that is gone is
// not found.
func TestPolicyRepoState(t *testing.T) {
	m := New(t, PolicyRepos)

	created := send(t, m, http.MethodPost, policyReposPath, policyRepoBody, http.StatusOK)
	send(t, m, http.MethodPost, otherPolicyReposPath, `{"key": "policies",
		"url": "git@github.com:acme/other.git", "credentials": {"username": "git",
		"private_key": "other"}}`, http.StatusOK)

	policies := `{"id": "` + ObjectID(1) + `", "key": "policies",
		"url": "git@github.com:acme/policies.git", "main_branch_name": "release",
		"activate_when_validated": true, "status": "pending",
		"credentials": {"auth_type": "ssh", "username": "git", "private_key": "********",
			"public_key": "ssh-ed25519 AAAA"}}`
	wantObject(t, created, policies)
	wantIDFields(t, "the created policy repository", created)
	for _, path := range []string{
		policyReposPath + "/policies",
		"/v2/projects/" + ProjectKey + "/repos/policies",
		"/v2/projects/" + dashedID(ProjectID) + "/repos/" + strings.ToUpper(ObjectID(1)),
	} {
		wantObject(t, send(t, m, http.MethodGet, path, "", http.StatusOK), policies)
	}
	wantObject(t, send(t, m, http.MethodGet, otherPolicyReposPath+"/"+ObjectID(2), "",
		http.StatusOK), `{"id": "`+ObjectID(2)+`", "key": "policies",
		"url": "git@github.com:acme/other.git", "main_branch_name": "main",
		"activate_when_validated": false, "status": "pending",
		"credentials": {"auth_type": "ssh", "username": "git", "private_key": "********",
			"public_key": null}}`)
	send(t, m, http.MethodGet, otherPolicyReposPath+"/"+ObjectID(1), "", http.StatusNotFound)
	send(t, m, http.MethodGet, "/v2/projects/missing/repos/policies", "", http.StatusNotFound)
	wantFields(t, send(t, m, http.MethodGet, "/v2/projects/"+OtherProjectKey, "",
		http.StatusOK), `{"id": "`+OtherProjectID+`"}`)
	wantFields(t, send(t, m, http.MethodPost, policyReposPath, policyRepoBody,
		http.StatusConflict), `{"error_code": "DUPLICATE_ENTITY"}`)
	wantStoredKeys(t, m, "policy_repos/"+OtherProjectKey+":policies",
		"policy_repos/"+ProjectKey+":policies")

	send(t, m, http.MethodDelete, policyReposPath+"/"+ObjectID(1), "", http.StatusNoContent)
	send(t, m, http.MethodGet, policyReposPath+"/policies", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, policyReposPath+"/policies", "", http.StatusNotFound)
	send(t, m, http.MethodDelete, "/v2/projects/missing/repos/policies", "",
		http.StatusNotFound)
	wantStoredKeys(t, m, "policy_repos/"+OtherProjectKey+":policies")
}

// TestPolicyRepoActivation checks that a project has no active repository until
// ValidatePolicyRepos validates one created with activate_when_validated, that
// validation leaves a repository without it inactive, that the last one validated
// with it becomes the active one in place of the one before, that the active
// repository of a project is not that of another, that SetStored can activate a
// repository, and that deleting the active repository leaves the project with
// none.
func TestPolicyRepoActivation(t *testing.T) {
	m := New(t, PolicyRepos)
	activePath := policyReposPath + "/active"
	repo := func(key string, activate bool) string {
		flag := "false"
		if activate {
			flag = "true"
		}
		return `{"key": "` + key + `", "url": "git@github.com:acme/` + key + `.git",
			"activate_when_validated": ` + flag + `,
			"credentials": {"username": "git", "private_key": "key"}}`
	}

	send(t, m, http.MethodPost, policyReposPath, repo("first", true), http.StatusOK)
	send(t, m, http.MethodPost, policyReposPath, repo("manual", false), http.StatusOK)
	send(t, m, http.MethodGet, activePath, "", http.StatusNotFound)

	m.ValidatePolicyRepos()
	wantFields(t, send(t, m, http.MethodGet, activePath, "", http.StatusOK),
		`{"key": "first", "status": "valid", "credentials": {"auth_type": "ssh",
		"username": "git", "private_key": "********", "public_key": null}}`)
	wantFields(t, send(t, m, http.MethodGet, policyReposPath+"/manual", "", http.StatusOK),
		`{"status": "valid"}`)
	send(t, m, http.MethodGet, otherPolicyReposPath+"/active", "", http.StatusNotFound)
	send(t, m, http.MethodGet, "/v2/projects/missing/repos/active", "", http.StatusNotFound)

	send(t, m, http.MethodPost, policyReposPath, repo("second", true), http.StatusOK)
	m.SetStored("policy_repos/"+ProjectKey+":first", map[string]any{"status": "invalid"})
	m.ValidatePolicyRepos()
	wantFields(t, send(t, m, http.MethodGet, activePath, "", http.StatusOK),
		`{"key": "second"}`)
	wantFields(t, send(t, m, http.MethodGet, policyReposPath+"/first", "", http.StatusOK),
		`{"status": "invalid"}`)

	m.SetStored("policy_repos/"+ProjectKey+":second", map[string]any{"active": false})
	m.SetStored("policy_repos/"+ProjectKey+":manual", map[string]any{"active": true})
	wantFields(t, send(t, m, http.MethodGet, activePath, "", http.StatusOK),
		`{"key": "manual"}`)
	send(t, m, http.MethodDelete, policyReposPath+"/manual", "", http.StatusNoContent)
	send(t, m, http.MethodGet, activePath, "", http.StatusNotFound)
}

// TestPolicyRepoBodyErrors sends bodies the API rejects and checks that none
// changes what the fake stores.
func TestPolicyRepoBodyErrors(t *testing.T) {
	const credentials = `"credentials": {"username": "git", "private_key": "key"}`
	tests := []struct {
		name, path, body string
		wantStatus       int
	}{
		{
			name: "key missing", path: policyReposPath,
			body: `{"url": "u", ` + credentials + `}`,
		},
		{
			name: "key with a dot", path: policyReposPath,
			body: `{"key": "a.b", "url": "u", ` + credentials + `}`,
		},
		{
			name: "url missing", path: policyReposPath,
			body: `{"key": "policies", ` + credentials + `}`,
		},
		{
			name: "main branch name not a string", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "main_branch_name": 1, ` +
				credentials + `}`,
		},
		{
			name: "activate when validated not a boolean", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "activate_when_validated": "yes", ` +
				credentials + `}`,
		},
		{
			name: "credentials missing", path: policyReposPath,
			body: `{"key": "policies", "url": "u"}`,
		},
		{
			name: "username missing", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "credentials": {"private_key": "key"}}`,
		},
		{
			name: "private key missing", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "credentials": {"username": "git"}}`,
		},
		{
			name: "auth type not ssh", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "credentials": {"auth_type": "https",
				"username": "git", "private_key": "key"}}`,
		},
		{
			name: "public key not a string", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "credentials": {"username": "git",
				"private_key": "key", "public_key": 1}}`,
		},
		{
			name: "unknown credentials field", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "credentials": {"username": "git",
				"private_key": "key", "password": "x"}}`,
		},
		{
			name: "unknown field", path: policyReposPath,
			body: `{"key": "policies", "url": "u", "color": "red", ` + credentials + `}`,
		},
		{
			name: "unknown project", path: "/v2/projects/missing/repos",
			body: `{"key": "policies", "url": "u", ` + credentials + `}`, wantStatus: 404,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := New(t, PolicyRepos)
			wantStatus := tt.wantStatus
			if wantStatus == 0 {
				wantStatus = http.StatusUnprocessableEntity
			}

			send(t, m, http.MethodPost, tt.path, tt.body, wantStatus)

			wantStoredKeys(t, m)
		})
	}
}
