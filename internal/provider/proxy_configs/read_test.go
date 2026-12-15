package proxy_configs

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// proxyConfigWithSecret is the billing proxy config with this auth mechanism as
// the Permit API returns it, with secret as the JSON of its secret field.
func proxyConfigWithSecret(mechanism, secret string) string {
	return `{
	"id": "00000000000040008000000000000001", "key": "billing", "name": "Billing API",
	"organization_id": "org", "project_id": "project", "environment_id": "env",
	"auth_mechanism": "` + mechanism + `", "secret": ` + secret + `, "created_by": "api",
	"mapping_rules": [{"url": "https://billing.example.com/v1/invoices",
		"http_method": "get", "resource": "invoice", "headers": {}}]
}`
}

// TestReadKeepsAMaskedSecretOutOfTheState reads a proxy config whose secret the API
// masks, as it does to an API key that may not update the proxy config, a string
// whatever the auth mechanism, and one whose secret the API returns null, as for a
// proxy config without a secret. A refresh of a masked secret must keep the secret
// in the state, and an import, whose state has no secret yet, must leave
// auth_secret null and warn that the configuration must set it. A null secret
// leaves auth_secret null, so the next plan sends the secret, with a warning that
// does not blame the API key.
func TestReadKeepsAMaskedSecretOutOfTheState(t *testing.T) {
	const masked = `"********"`
	bearer := &authSecretModel{Bearer: types.StringValue("example-bearer-token")}
	headers := &authSecretModel{Headers: map[string]types.String{
		"x-api-key": types.StringValue("example-api-key"),
	}}
	tests := map[string]struct {
		mechanism, secretJSON string
		state, want           *authSecretModel
		// wantWarning is a part of the one warning Read must give, or "" for none.
		wantWarning string
	}{
		"Bearer refresh": {
			mechanism: "Bearer", secretJSON: masked, state: bearer, want: bearer,
		},
		"Basic refresh": {
			mechanism: "Basic", secretJSON: masked,
			state: &authSecretModel{Basic: types.StringValue("example-user:example-password")},
			want:  &authSecretModel{Basic: types.StringValue("example-user:example-password")},
		},
		"Headers refresh": {
			mechanism: "Headers", secretJSON: masked, state: headers, want: headers,
		},
		"Bearer import": {
			mechanism: "Bearer", secretJSON: masked,
			wantWarning: "masked, as it does to an API key that may not update the proxy " +
				"config, so the state has no auth_secret. Set auth_secret in the configuration",
		},
		"Headers import": {
			mechanism: "Headers", secretJSON: masked,
			wantWarning: "masked, as it does to an API key that may not update the proxy " +
				"config, so the state has no auth_secret. Set auth_secret in the configuration",
		},
		"Headers refresh of a null secret": {
			mechanism: "Headers", secretJSON: "null", state: headers,
			wantWarning: `returned proxy config "billing" without a secret, so the state has ` +
				"no auth_secret. The next apply sends the auth_secret of the configuration",
		},
		"Bearer import of a null secret": {
			mechanism: "Bearer", secretJSON: "null",
			wantWarning: `returned proxy config "billing" without a secret`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					wantPath := "/v2/facts/" + mockpermit.ProjectID + "/" +
						mockpermit.EnvironmentID + "/proxy_configs/billing"
					if r.Method != http.MethodGet || r.URL.Path != wantPath {
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
						http.NotFound(w, r)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(proxyConfigWithSecret(tt.mechanism, tt.secretJSON)))
				}))
			defer server.Close()
			r := &proxyConfigResource{client: testClient(server.URL)}
			state := proxyConfigState(t, proxyConfigModel{
				Id:  types.StringValue("00000000000040008000000000000001"),
				Key: types.StringValue("billing"), AuthSecret: tt.state,
			})
			response := resource.ReadResponse{State: state}

			r.Read(t.Context(), resource.ReadRequest{State: state}, &response)

			if response.Diagnostics.HasError() {
				t.Fatalf("Read diagnostics = %v", response.Diagnostics)
			}
			var got proxyConfigModel
			if diags := response.State.Get(t.Context(), &got); diags.HasError() {
				t.Fatalf("reading the state Read set: %v", diags)
			}
			if got.AuthMechanism.ValueString() != tt.mechanism {
				t.Errorf("auth_mechanism = %s, want %s", got.AuthMechanism, tt.mechanism)
			}
			if !reflect.DeepEqual(got.AuthSecret, tt.want) {
				t.Errorf("auth_secret = %+v, want %+v", got.AuthSecret, tt.want)
			}
			warnings := response.Diagnostics.Warnings()
			if tt.wantWarning == "" {
				if len(warnings) != 0 {
					t.Errorf("Read warnings = %v, want none", warnings)
				}
				return
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0].Detail(), tt.wantWarning) {
				t.Errorf("Read warnings = %v, want one containing %q", warnings, tt.wantWarning)
			}
		})
	}
}

// proxyConfigState returns a proxy config state that holds model.
func proxyConfigState(t *testing.T, model proxyConfigModel) tfsdk.State {
	t.Helper()
	var schema resource.SchemaResponse
	(&proxyConfigResource{}).Schema(t.Context(), resource.SchemaRequest{}, &schema)
	state := tfsdk.State{
		Schema: schema.Schema,
		Raw:    tftypes.NewValue(schema.Schema.Type().TerraformType(t.Context()), nil),
	}
	if diags := state.Set(t.Context(), &model); diags.HasError() {
		t.Fatalf("setting the state: %v", diags)
	}
	return state
}
