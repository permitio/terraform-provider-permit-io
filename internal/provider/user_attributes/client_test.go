package user_attributes

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permitConfig "github.com/permitio/permit-golang/pkg/config"
	"github.com/permitio/permit-golang/pkg/openapi"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/config"
)

// TestErrorsRedactCredentials answers each call of the client, which the resource
// and the data source make, with an error that echoes the API key and other
// credentials. The SDK passes the generated client's error on without redacting
// it, so the test checks that the diagnostic the resource and the data source make
// of it shows the answer as the SDK redacts its own errors.
func TestErrorsRedactCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, mockpermit.CredentialsBody)
	}))
	defer server.Close()
	useProviderAPIKey(t, mockpermit.APIKey)
	client := userAttributesClient{client: permit.NewPermit(
		permitConfig.NewConfigBuilder(mockpermit.APIKey).
			WithApiUrl(server.URL).
			WithContext(permitConfig.NewPermitContext(permitConfig.EnvironmentAPIKeyLevel,
				mockpermit.ProjectID, mockpermit.EnvironmentID)).
			Build())}
	plan := userAttributeModel{
		Key:         types.StringValue("tier"),
		Type:        types.StringValue("string"),
		Description: types.StringValue("The user's tier"),
	}
	calls := []struct {
		operation string
		call      func(ctx context.Context) error
	}{
		{"create", func(ctx context.Context) error {
			_, err := client.Create(ctx, plan)
			return err
		}},
		{"read", func(ctx context.Context) error {
			_, err := client.Read(ctx, "tier")
			return err
		}},
		{"update", func(ctx context.Context) error {
			_, err := client.Update(ctx, "tier", plan)
			return err
		}},
		{"delete", func(ctx context.Context) error { return client.Delete(ctx, "tier") }},
	}

	for _, c := range calls {
		t.Run(c.operation, func(t *testing.T) {
			err := c.call(t.Context())

			var openAPIErr *openapi.GenericOpenAPIError
			if !errors.As(err, &openAPIErr) {
				t.Fatalf("%s error = %v (%T), want the generated client's error", c.operation,
					err, err)
			}
			detail := common.APIErrorDetail(c.operation, "user attribute", "tier", err)
			want := "Unable to " + c.operation + ` user attribute "tier": 400 Bad Request: ` +
				mockpermit.RedactedCredentialsBody
			if detail != want {
				t.Errorf("APIErrorDetail =\n%q, want\n%q", detail, want)
			}
		})
	}
}

// useProviderAPIKey makes apiKey the API key of the provider's configuration until
// the test ends, as the provider's Configure does.
func useProviderAPIKey(t *testing.T, apiKey string) {
	t.Helper()
	previous := config.GetAPI()
	config.SetAPI(config.API{Key: apiKey})
	t.Cleanup(func() {
		if previous == nil {
			config.SetAPI(config.API{})
			return
		}
		config.SetAPI(*previous)
	})
}
