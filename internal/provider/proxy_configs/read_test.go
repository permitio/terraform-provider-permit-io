package proxy_configs

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	permitconfig "github.com/permitio/permit-golang/pkg/config"
	"github.com/permitio/permit-golang/pkg/permit"
)

// maskedProxyConfig is the billing proxy config as the Permit API returns it to
// an API key that may not update it: with the secret masked.
const maskedProxyConfig = `{
	"id": "00000000-0000-4000-8000-000000000001", "key": "billing", "name": "Billing API",
	"organization_id": "org", "project_id": "project", "environment_id": "env",
	"auth_mechanism": "Bearer", "secret": "********", "created_by": "api",
	"mapping_rules": [{"url": "https://billing.example.com/v1/invoices",
		"http_method": "get", "resource": "invoice", "headers": {}}]
}`

// TestReadKeepsAMaskedSecretOutOfTheState reads a proxy config whose secret the API
// masks. A refresh must keep the secret in the state, and an import, whose state
// has no secret yet, must leave auth_secret null and warn that the configuration
// must set it.
func TestReadKeepsAMaskedSecretOutOfTheState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet ||
			r.URL.Path != "/v2/facts/project/env/proxy_configs/billing" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(maskedProxyConfig))
	}))
	defer server.Close()
	sdkConfig := permitconfig.NewConfigBuilder("permit_key_test").WithApiUrl(server.URL).Build()
	sdkConfig.Context = permitconfig.NewPermitContext(permitconfig.EnvironmentAPIKeyLevel,
		"project", "env")
	r := &proxyConfigResource{client: proxyConfigClient{client: permit.NewPermit(sdkConfig)}}

	tests := map[string]struct {
		secret      *authSecretModel
		wantWarning bool
	}{
		"refresh": {secret: &authSecretModel{Bearer: types.StringValue("example-bearer-token")}},
		"import":  {secret: nil, wantWarning: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			state := proxyConfigState(t, proxyConfigModel{
				Id:  types.StringValue("00000000-0000-4000-8000-000000000001"),
				Key: types.StringValue("billing"), AuthSecret: tt.secret,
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
			if !secretsEqual(got.AuthSecret, tt.secret) {
				t.Errorf("auth_secret = %+v, want %+v", got.AuthSecret, tt.secret)
			}
			warnings := response.Diagnostics.Warnings()
			if !tt.wantWarning {
				if len(warnings) != 0 {
					t.Errorf("Read warnings = %v, want none", warnings)
				}
				return
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0].Detail(),
				"Set auth_secret in the configuration") {
				t.Errorf("Read warnings = %v, want one that says to set auth_secret", warnings)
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

// secretsEqual reports whether two auth_secret values are the same, both null
// included.
func secretsEqual(a, b *authSecretModel) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Basic.Equal(b.Basic) && a.Bearer.Equal(b.Bearer) && len(a.Headers) == len(b.Headers)
}
