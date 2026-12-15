package users

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	model := userResourceModel{
		Key:        types.StringValue("alice"),
		Attributes: jsontypes.NewNormalizedNull(),
	}
	client := func(url string) userResourceClient {
		return userResourceClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.Users,
		map[string]func(ctx context.Context, url string){
			"users.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.create(ctx, model)
			},
			"users.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "alice", model.Attributes)
			},
			"users.update (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.update(ctx, model)
			},
			"users.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, "alice")
			},
		})
}

// TestClientRejectsAttributesThatAreNotAnObject checks that create and update fail
// before they send a request when the attributes are not a JSON object, which the
// schema's validator otherwise stops at plan time.
func TestClientRejectsAttributesThatAreNotAnObject(t *testing.T) {
	model := userResourceModel{
		Key: types.StringValue("alice"), Attributes: jsontypes.NewNormalizedValue(`[1]`),
	}
	client := userResourceClient{api: apiclient.New(apiclient.Config{
		HTTPClient: &http.Client{Transport: refuseRequests{t}}, URL: "http://permit.invalid",
		Key: mockpermit.APIKey, ProjectID: mockpermit.ProjectID,
		EnvironmentID: mockpermit.EnvironmentID,
	})}
	calls := map[string]func() (userResourceModel, error){
		"create": func() (userResourceModel, error) { return client.create(t.Context(), model) },
		"update": func() (userResourceModel, error) { return client.update(t.Context(), model) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			_, err := call()

			if err == nil || !strings.HasPrefix(err.Error(), "attributes: ") {
				t.Errorf("%s() = %v, want an error about the attributes", name, err)
			}
		})
	}
}

// refuseRequests is an http.RoundTripper that fails the test on any request.
type refuseRequests struct {
	t *testing.T
}

func (r refuseRequests) RoundTrip(req *http.Request) (*http.Response, error) {
	r.t.Errorf("unexpected request %s %s", req.Method, req.URL)
	return nil, errors.New("no request expected")
}

// TestCreateErrorDetailGivesTheImportOnlyForAConflict checks that a failed create
// says how to import the user only when the API answers that the user exists.
func TestCreateErrorDetailGivesTheImportOnlyForAConflict(t *testing.T) {
	const importCommand = `terraform import permitio_user.<name> "ci|bot"`
	tests := []struct {
		name       string
		err        error
		wantImport bool
	}{
		{"conflict", common.NewAPIStatusError(http.StatusConflict, []byte(`{}`), "k"), true},
		{"wrapped conflict", errors.Join(errors.New("creating"),
			common.NewAPIStatusError(http.StatusConflict, []byte(`{}`), "k")), true},
		{"validation error",
			common.NewAPIStatusError(http.StatusUnprocessableEntity, []byte(`{}`), "k"), false},
		{"network error", errors.New("connection refused"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			detail := createErrorDetail("ci|bot", tt.err)

			if !strings.HasPrefix(detail, `Unable to create user "ci|bot": `) {
				t.Errorf("createErrorDetail() = %q, want it to name the user", detail)
			}
			if got := strings.Contains(detail, importCommand); got != tt.wantImport {
				t.Errorf("createErrorDetail() = %q; has %q: %v, want %v", detail,
					importCommand, got, tt.wantImport)
			}
		})
	}
}
