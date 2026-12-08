package proxy_configs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/config"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestHTTPRoutesMatchTheClient sends the update the client builds itself to a mock
// that serves only the route for it, and checks that the route receives it. The
// proxy config is a placeholder: the mock answers 404 for it.
func TestHTTPRoutesMatchTheClient(t *testing.T) {
	model := proxyConfigModel{
		Key:           types.StringValue("x"),
		Name:          types.StringValue("x"),
		AuthMechanism: types.StringValue("Bearer"),
		AuthSecret:    &authSecretModel{Bearer: types.StringValue("x")},
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ProxyConfigs,
		map[string]func(ctx context.Context, url string){
			"proxy_configs.update (HTTP)": func(ctx context.Context, url string) {
				client := proxyConfigClient{api: &config.API{
					HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
					ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
				}}
				_, _ = client.update(ctx, model, nil)
			},
		})
}

// TestUpdateNeedsAConfiguredEnvironment checks that an update fails with a clear
// error, and sends nothing, before the provider is configured or with an API key
// that is not scoped to an environment.
func TestUpdateNeedsAConfiguredEnvironment(t *testing.T) {
	tests := map[string]struct {
		api  *config.API
		want error
	}{
		"not configured": {api: nil, want: errNotConfigured},
		"no HTTP client": {
			api: &config.API{
				URL: "http://127.0.0.1:1", ProjectID: "project", EnvironmentID: "env",
			},
			want: errNotConfigured,
		},
		"no environment": {
			api:  &config.API{HTTPClient: httpclient.New("test"), URL: "http://127.0.0.1:1"},
			want: errNoEnvironment,
		},
		"no project ID": {
			api: &config.API{
				HTTPClient: httpclient.New("test"), URL: "http://127.0.0.1:1",
				EnvironmentID: "env",
			},
			want: errNoEnvironment,
		},
		"no environment ID": {
			api: &config.API{
				HTTPClient: httpclient.New("test"), URL: "http://127.0.0.1:1",
				ProjectID: "project",
			},
			want: errNoEnvironment,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			client := proxyConfigClient{api: tt.api}

			_, err := client.update(t.Context(), proxyConfigModel{}, nil)

			if !errors.Is(err, tt.want) {
				t.Errorf("update error = %v, want %v", err, tt.want)
			}
		})
	}
}

// TestUpdateErrorRedactsCredentials answers the update with a 422 that echoes the
// API key and the proxy config's credentials, and checks that neither the update's
// error nor the diagnostic the resource makes of it shows them, and that the
// diagnostic shows the answer as the SDK redacts its own errors. The provider is
// not configured in this test, so only the client can redact the API key it sent.
func TestUpdateErrorRedactsCredentials(t *testing.T) {
	model := proxyConfigModel{
		Key:           types.StringValue("billing"),
		Name:          types.StringValue("Billing"),
		AuthMechanism: types.StringValue("Bearer"),
		AuthSecret:    &authSecretModel{Bearer: types.StringValue("bearer-s3cr3t-value")},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, mockpermit.CredentialsBody)
	}))
	defer server.Close()
	client := proxyConfigClient{api: &config.API{
		HTTPClient: httpclient.New("test"), URL: server.URL, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	}}

	_, err := client.update(t.Context(), model, nil)

	if err == nil {
		t.Fatal("update error = nil, want the API's 422")
	}
	for _, credential := range mockpermit.Credentials {
		if strings.Contains(err.Error(), credential) {
			t.Errorf("update error = %q, want it without %q", err, credential)
		}
	}
	detail := common.APIErrorDetail("update", "proxy config", "billing", err)
	want := `Unable to update proxy config "billing": 422 Unprocessable Entity: ` +
		mockpermit.RedactedCredentialsBody
	if detail != want {
		t.Errorf("APIErrorDetail =\n%q, want\n%q", detail, want)
	}
}

// TestUpdateUnexpectedSuccessHidesTheBody answers the update with a success status
// other than 200 and a body that holds the proxy config's secret and other data,
// and checks that the update fails with an error that gives only the status, as
// does the diagnostic the resource makes of it: the body of a successful response
// is the proxy config itself, which is never shown.
func TestUpdateUnexpectedSuccessHidesTheBody(t *testing.T) {
	model := proxyConfigModel{
		Key:           types.StringValue("billing"),
		Name:          types.StringValue("Billing"),
		AuthMechanism: types.StringValue("Bearer"),
		AuthSecret:    &authSecretModel{Bearer: types.StringValue("bearer-s3cr3t-value")},
	}
	tests := map[int]string{
		http.StatusCreated:   "API request answered with unexpected status 201 Created",
		http.StatusAccepted:  "API request answered with unexpected status 202 Accepted",
		http.StatusNoContent: "API request answered with unexpected status 204 No Content",
	}
	for status, want := range tests {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					// A 204 has no body: the server drops it.
					_, _ = io.WriteString(w, mockpermit.CredentialsBody)
				}))
			defer server.Close()
			client := proxyConfigClient{api: &config.API{
				HTTPClient: httpclient.New("test"), URL: server.URL, Key: mockpermit.APIKey,
				ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
			}}

			_, err := client.update(t.Context(), model, nil)

			if err == nil || err.Error() != want {
				t.Fatalf("update error = %v, want %q", err, want)
			}
			detail := common.APIErrorDetail("update", "proxy config", "billing", err)
			wantDetail := `Unable to update proxy config "billing": ` + want
			if detail != wantDetail {
				t.Errorf("APIErrorDetail = %q, want %q", detail, wantDetail)
			}
		})
	}
}
