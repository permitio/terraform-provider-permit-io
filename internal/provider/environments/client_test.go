package environments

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

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) environmentClient {
		return environmentClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.Environments,
		map[string]func(ctx context.Context, url string){
			"environments.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.create(ctx, mockpermit.ProjectKey,
					environmentCreate{Key: "staging", Name: "Staging"})
			},
			"environments.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, mockpermit.ProjectKey, "staging")
			},
			"environments.update (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.update(ctx, mockpermit.ProjectKey, "staging",
					environmentUpdate{Name: "Staging"})
			},
			"environments.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, mockpermit.ProjectKey, "staging")
			},
			"environments.readProject (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.readProject(ctx, mockpermit.ProjectKey)
			},
		})
}

// TestCreateErrorDetail checks that a failed create says, when the API answers
// that the key is taken, how to import the environment that has it and to wait
// when one that had it was deleted within the hour; which API keys can create one
// when the API refuses the key; and nothing for other errors.
func TestCreateErrorDetail(t *testing.T) {
	const importHint = `To manage it with Terraform, import it instead of creating it, ` +
		`with an import block or with:

  terraform import permitio_environment.<name> "billing:staging"`
	const waitHint = "Or an environment with this key was deleted within the last hour, " +
		"such as by a destroy of this configuration: the API keeps a deleted " +
		"environment's key for an hour, so wait before you create it again."
	const keyHint = "Creating an environment needs a project-level or organization-level " +
		"API key of its project. An environment-level key cannot create one."
	tests := []struct {
		name string
		err  error
		// want are in the detail; no hint is, unless want has it.
		want []string
	}{
		{
			name: "conflict", err: common.NewAPIStatusError(http.StatusConflict, nil, ""),
			want: []string{importHint, waitHint},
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
			want: []string{`Unable to create environment "staging"`},
		},
		{
			name: "not an API answer", err: errors.New("sending the request: refused"),
			want: []string{"refused"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := createErrorDetail("billing", "staging", tt.err)

			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("createErrorDetail() = %q, want it to contain %q", got, want)
				}
			}
			for _, hint := range []string{importHint, waitHint, keyHint} {
				if !slices.Contains(tt.want, hint) && strings.Contains(got, hint) {
					t.Errorf("createErrorDetail() = %q, want no %q", got, hint)
				}
			}
		})
	}
}
