package projects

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
	client := func(url string) projectClient {
		return projectClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.Projects,
		map[string]func(ctx context.Context, url string){
			"projects.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.create(ctx, projectCreate{Key: "billing", Name: "Billing"})
			},
			"projects.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "billing")
			},
			"projects.update (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.update(ctx, "billing", projectUpdate{Name: "Billing"})
			},
			"projects.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, "billing")
			},
		})
}

// TestCreateErrorDetail checks that a failed create says, when the API answers
// that the key is taken, how to import the project that has it; which API key can
// create one when the API refuses the key; and nothing for other errors.
func TestCreateErrorDetail(t *testing.T) {
	const importHint = `To manage it with Terraform, import it instead of creating it, ` +
		`with an import block or with:

  terraform import permitio_project.<name> "billing"`
	const keyHint = "Creating a project needs an organization-level API key. A " +
		"project-level or environment-level key cannot create one."
	tests := []struct {
		name string
		err  error
		// want are in the detail; no hint is, unless want has it.
		want []string
	}{
		{
			name: "conflict", err: common.NewAPIStatusError(http.StatusConflict, nil, ""),
			want: []string{importHint},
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
			want: []string{`Unable to create project "billing"`},
		},
		{
			name: "not an API answer", err: errors.New("sending the request: refused"),
			want: []string{"refused"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := createErrorDetail("billing", tt.err)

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
