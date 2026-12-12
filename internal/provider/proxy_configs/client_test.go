package proxy_configs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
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
				client := proxyConfigClient{api: apiclient.New(apiclient.Config{
					HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
					ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
				})}
				_, _ = client.update(ctx, model, nil)
			},
		})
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
	client := proxyConfigClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: server.URL, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}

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

// TestUpdateUndecodableAnswerHidesTheBody answers the update with a success status
// and a body that is cut short, so not a proxy config, but holds secrets and other
// data, and
// checks that the update fails with an error that, like the diagnostic the
// resource makes of it, shows nothing from the body: the body of a successful
// response is the proxy config itself, which is never shown.
func TestUpdateUndecodableAnswerHidesTheBody(t *testing.T) {
	model := proxyConfigModel{
		Key:           types.StringValue("billing"),
		Name:          types.StringValue("Billing"),
		AuthMechanism: types.StringValue("Bearer"),
		AuthSecret:    &authSecretModel{Bearer: types.StringValue("bearer-s3cr3t-value")},
	}
	want := "decoding the answer to PATCH /v2/facts/" + mockpermit.ProjectID + "/" +
		mockpermit.EnvironmentID + "/proxy_configs/billing: "
	for _, status := range []int{http.StatusOK, http.StatusCreated, http.StatusNoContent} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					// A 204 has no body: the server drops it.
					_, _ = io.WriteString(w, strings.TrimSuffix(mockpermit.CredentialsBody, "}"))
				}))
			defer server.Close()
			client := proxyConfigClient{api: apiclient.New(apiclient.Config{
				HTTPClient: httpclient.New("test"), URL: server.URL, Key: mockpermit.APIKey,
				ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
			})}

			_, err := client.update(t.Context(), model, nil)

			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("update error = %v, want one starting with %q", err, want)
			}
			detail := common.APIErrorDetail("update", "proxy config", "billing", err)
			for _, shown := range []string{err.Error(), detail} {
				for _, hidden := range append([]string{"INVALID_PROXY_CONFIG", "[REDACTED]"},
					mockpermit.Credentials...) {
					if strings.Contains(shown, hidden) {
						t.Errorf("%q shows %q from the body", shown, hidden)
					}
				}
			}
		})
	}
}
