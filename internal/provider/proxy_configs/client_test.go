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

// TestHTTPRoutesMatchTheClient sends each request the client builds itself to a
// mock that serves only the route for it, and checks that the route receives it.
// The proxy config is a placeholder: the mock answers 404 or 422 for it.
func TestHTTPRoutesMatchTheClient(t *testing.T) {
	model := proxyConfigModel{
		Key:           types.StringValue("x"),
		Name:          types.StringValue("x"),
		AuthMechanism: types.StringValue("Bearer"),
		AuthSecret:    &authSecretModel{Bearer: types.StringValue("x")},
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ProxyConfigs,
		map[string]func(ctx context.Context, url string){
			"proxy_configs.create (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.create(ctx, model)
			},
			"proxy_configs.get (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.get(ctx, model)
			},
			"proxy_configs.update (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.update(ctx, model, nil)
			},
		})
}

// proxyConfigCalls are the client's calls that send a request it builds itself,
// each with the method and path it sends, by name.
var proxyConfigCalls = []struct {
	name, method, path string
	call               func(ctx context.Context, c proxyConfigClient, model proxyConfigModel) error
}{
	{
		name: "create", method: http.MethodPost, path: "/proxy_configs",
		call: func(ctx context.Context, c proxyConfigClient, model proxyConfigModel) error {
			_, err := c.create(ctx, model)
			return err
		},
	},
	{
		name: "read", method: http.MethodGet, path: "/proxy_configs/billing",
		call: func(ctx context.Context, c proxyConfigClient, model proxyConfigModel) error {
			_, _, err := c.read(ctx, model)
			return err
		},
	},
	{
		name: "update", method: http.MethodPatch, path: "/proxy_configs/billing",
		call: func(ctx context.Context, c proxyConfigClient, model proxyConfigModel) error {
			_, err := c.update(ctx, model, nil)
			return err
		},
	},
}

// billingModel is a Headers proxy config with a secret, as a plan holds it.
func billingModel() proxyConfigModel {
	return proxyConfigModel{
		Key:           types.StringValue("billing"),
		Name:          types.StringValue("Billing"),
		AuthMechanism: types.StringValue("Headers"),
		AuthSecret: &authSecretModel{Headers: map[string]types.String{
			"x-api-key": types.StringValue("headers-s3cr3t-value"),
		}},
	}
}

// TestRequestErrorRedactsCredentials answers each request with a 422 that echoes
// the API key and the proxy config's credentials, and checks that neither the
// call's error nor the diagnostic the resource makes of it shows them, and that
// the diagnostic shows the answer as the SDK redacts its own errors. The provider
// is not configured in this test, so only the client can redact the API key it
// sent.
func TestRequestErrorRedactsCredentials(t *testing.T) {
	for _, tt := range proxyConfigCalls {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if r.Method != tt.method {
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = io.WriteString(w, mockpermit.CredentialsBody)
				}))
			defer server.Close()

			err := tt.call(t.Context(), testClient(server.URL), billingModel())

			if err == nil {
				t.Fatal("error = nil, want the API's 422")
			}
			for _, credential := range mockpermit.Credentials {
				if strings.Contains(err.Error(), credential) {
					t.Errorf("error = %q, want it without %q", err, credential)
				}
			}
			detail := common.APIErrorDetail(tt.name, "proxy config", "billing", err)
			want := `Unable to ` + tt.name + ` proxy config "billing": 422 Unprocessable ` +
				`Entity: ` + mockpermit.RedactedCredentialsBody
			if detail != want {
				t.Errorf("APIErrorDetail =\n%q, want\n%q", detail, want)
			}
		})
	}
}

// TestUndecodableAnswerHidesTheBody answers each request with a success status
// and a body that is cut short, so not a proxy config, but holds secrets and other
// data, and checks that the call fails with an error that, like the diagnostic the
// resource makes of it, shows nothing from the body: the body of a successful
// response is the proxy config itself, which is never shown.
func TestUndecodableAnswerHidesTheBody(t *testing.T) {
	for _, tt := range proxyConfigCalls {
		for _, status := range []int{http.StatusOK, http.StatusCreated, http.StatusNoContent} {
			t.Run(tt.name+" "+strconv.Itoa(status), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(
					func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(status)
						// A 204 has no body: the server drops it.
						_, _ = io.WriteString(w,
							strings.TrimSuffix(mockpermit.CredentialsBody, "}"))
					}))
				defer server.Close()
				want := "decoding the answer to " + tt.method + " /v2/facts/" +
					mockpermit.ProjectID + "/" + mockpermit.EnvironmentID + tt.path + ": "

				err := tt.call(t.Context(), testClient(server.URL), billingModel())

				if err == nil || !strings.HasPrefix(err.Error(), want) {
					t.Fatalf("error = %v, want one starting with %q", err, want)
				}
				detail := common.APIErrorDetail(tt.name, "proxy config", "billing", err)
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
}

// TestWrongSecretFormFails answers each request with a Headers proxy config whose
// secret is a string that is not the mask, and checks that the call fails with an
// error that says so, without the secret.
func TestWrongSecretFormFails(t *testing.T) {
	for _, tt := range proxyConfigCalls {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"id": "1", "key": "billing", "name": "Billing",
						"auth_mechanism": "Headers", "secret": "headers-s3cr3t-value",
						"mapping_rules": []}`)
				}))
			defer server.Close()

			err := tt.call(t.Context(), testClient(server.URL), billingModel())

			want := "reading the proxy config the API returned: the API returned a secret of " +
				"the wrong form for the auth_mechanism Headers"
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("error = %v, want one starting with %q", err, want)
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("error = %q shows the secret", err)
			}
		})
	}
}

// testClient returns a client that sends its requests to url.
func testClient(url string) proxyConfigClient {
	return proxyConfigClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}
}
