package policy_repos

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// testClient returns a client of the API at url.
func testClient(url string) policyRepoClient {
	return policyRepoClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID,
	})}
}

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	mockpermit.CheckHTTPRoutes(t, mockpermit.PolicyRepos,
		map[string]func(ctx context.Context, url string){
			"policy_repos.create (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.create(ctx, mockpermit.ProjectKey, policyRepoCreate{Key: "policies"})
			},
			"policy_repos.read (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.read(ctx, mockpermit.ProjectKey, "policies")
			},
			"policy_repos.readActive (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.readActive(ctx, mockpermit.ProjectKey)
			},
			"policy_repos.delete (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.delete(ctx, mockpermit.ProjectKey, "policies")
			},
			"policy_repos.readProject (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.readProject(ctx, mockpermit.ProjectKey)
			},
		})
}

// TestReadActive checks that readActive returns "" when the project has no active
// repository, which the API answers with a 404, the active repository's ID when
// it has one, and any other failure as an error.
func TestReadActive(t *testing.T) {
	m := mockpermit.New(t, mockpermit.PolicyRepos)
	c := testClient(m.URL)
	activePath := "/v2/projects/" + mockpermit.ProjectKey + "/repos/active"

	got, err := c.readActive(t.Context(), mockpermit.ProjectKey)
	if got != "" || err != nil {
		t.Errorf("readActive() of a project without one = %q, %v; want \"\", nil", got, err)
	}

	_, err = c.create(t.Context(), mockpermit.ProjectKey, policyRepoCreate{
		Key: "policies", URL: "git@github.com:acme/policies.git", MainBranchName: "main",
		ActivateWhenValidated: true,
		Credentials:           sshCredentials{Username: "git", PrivateKey: "key"},
	})
	if err != nil {
		t.Fatalf("creating the repository: %v", err)
	}
	m.ValidatePolicyRepos()
	got, err = c.readActive(t.Context(), mockpermit.ProjectKey)
	if got != mockpermit.ObjectID(1) || err != nil {
		t.Errorf("readActive() = %q, %v; want %q, nil", got, err, mockpermit.ObjectID(1))
	}

	stop := m.FailRequests(http.MethodGet, activePath, http.StatusForbidden, 0)
	defer stop()
	got, err = c.readActive(t.Context(), mockpermit.ProjectKey)
	var statusErr *common.APIStatusError
	if got != "" || !errors.As(err, &statusErr) || statusErr.StatusCode() != http.StatusForbidden {
		t.Errorf("readActive() on a 403 = %q, %v; want \"\" and the 403", got, err)
	}
}

// TestCreateErrorDetail checks that a failed create says, when the API answers
// that the key is taken, how to import the repository that has it; which API keys
// can create one when the API refuses the key; and nothing for other errors.
func TestCreateErrorDetail(t *testing.T) {
	const importHint = `To manage it with Terraform, import it instead of creating it, ` +
		`with an import block or with:

  terraform import permitio_policy_repo.<name> "billing:policies"`
	const keyHint = "Managing a policy repository needs a project-level or " +
		"organization-level API key of its project. An environment-level key cannot " +
		"create one."
	tests := []struct {
		name string
		err  error
		// want are in the detail; no hint is, unless want has it.
		want []string
	}{
		{
			name: "conflict", err: common.NewAPIStatusError(http.StatusConflict, nil, ""),
			want: []string{importHint, `The project "billing" may already have`},
		},
		{
			name: "unauthorized", err: common.NewAPIStatusError(http.StatusUnauthorized, nil, ""),
			want: []string{keyHint},
		},
		{
			name: "forbidden", err: common.NewAPIStatusError(http.StatusForbidden, nil, ""),
			want: []string{keyHint},
		},
		{
			name: "other status", err: common.NewAPIStatusError(http.StatusBadRequest, nil, ""),
			want: []string{`Unable to create policy repository "policies"`},
		},
		{
			name: "not an API answer", err: errors.New("sending the request: refused"),
			want: []string{"refused"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := createErrorDetail("billing", "policies", tt.err)

			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("createErrorDetail() = %q, want it to contain %q", got, want)
				}
			}
			for _, hint := range []string{importHint, keyHint} {
				if !slices.Contains(tt.want, hint) && strings.Contains(got, hint) {
					t.Errorf("createErrorDetail() = %q, want no %q", got, hint)
				}
			}
		})
	}
}
