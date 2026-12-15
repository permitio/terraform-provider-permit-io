package proxy_configs

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestFromProxyConfigReadDefaultsTheAuthMechanism reads a proxy config that the
// API returns without auth_mechanism, and checks that it gets the API's default,
// Bearer, instead of crashing the provider.
func TestFromProxyConfigReadDefaultsTheAuthMechanism(t *testing.T) {
	var model proxyConfigModel

	err := model.fromProxyConfigRead(&ProxyConfigRead{Key: "billing", Secret: "token"}, nil)

	if err != nil {
		t.Fatalf("fromProxyConfigRead error = %v", err)
	}
	if got := model.AuthMechanism.ValueString(); got != "Bearer" {
		t.Errorf("auth_mechanism = %q, want %q", got, "Bearer")
	}
	if got := model.AuthSecret.Bearer.ValueString(); got != "token" {
		t.Errorf("auth_secret.bearer = %q, want %q", got, "token")
	}
}

// TestFromProxyConfigReadSecret reads the secret of each auth mechanism in each
// form the spec gives it, a string, an object of header values or null, and the
// mask the API returns to an API key that may not update the proxy config. The
// secret the API returns replaces the one Terraform has, and a masked one keeps it.
// A null or missing one leaves no auth_secret, so the next plan sends the secret.
// A secret whose form does not fit the auth mechanism fails, without quoting the
// secret.
func TestFromProxyConfigReadSecret(t *testing.T) {
	known := &authSecretModel{Bearer: types.StringValue("known-token")}
	tests := []struct {
		name      string
		mechanism string
		// field is the JSON of the secret field; "" leaves the field out.
		field   string
		want    *authSecretModel
		wantErr string
	}{
		{
			name: "Bearer", mechanism: "Bearer", field: `"s3cr3t-token"`,
			want: &authSecretModel{Bearer: types.StringValue("s3cr3t-token")},
		},
		{
			name: "Basic", mechanism: "Basic", field: `"user:s3cr3t"`,
			want: &authSecretModel{Basic: types.StringValue("user:s3cr3t")},
		},
		{
			name: "Headers", mechanism: "Headers",
			field: `{"x-api-key": "s3cr3t-key", "x-tenant": "acme"}`,
			want: &authSecretModel{Headers: map[string]types.String{
				"x-api-key": types.StringValue("s3cr3t-key"),
				"x-tenant":  types.StringValue("acme"),
			}},
		},
		{
			name: "Headers without headers", mechanism: "Headers", field: `{}`,
			want: &authSecretModel{Headers: map[string]types.String{}},
		},
		{name: "Bearer masked", mechanism: "Bearer", field: `"********"`, want: known},
		{name: "Basic masked", mechanism: "Basic", field: `"********"`, want: known},
		{name: "Headers masked", mechanism: "Headers", field: `"********"`, want: known},
		{name: "null", mechanism: "Headers", field: `null`, want: nil},
		{name: "missing", mechanism: "Basic", field: "", want: nil},
		{
			name: "Bearer as an object", mechanism: "Bearer", field: `{"x-api-key": "s3cr3t"}`,
			wantErr: "a secret of the wrong form for the auth_mechanism Bearer, which takes a " +
				"string",
		},
		{
			name: "Basic as an object", mechanism: "Basic", field: `{"x-api-key": "s3cr3t"}`,
			wantErr: "a secret of the wrong form for the auth_mechanism Basic, which takes a " +
				"string",
		},
		{
			name: "Headers as a string", mechanism: "Headers", field: `"s3cr3t"`,
			wantErr: "a secret of the wrong form for the auth_mechanism Headers, which takes " +
				"an object of header values",
		},
		{
			name: "Bearer as a number", mechanism: "Bearer", field: `12345`,
			wantErr: "a secret of the wrong form for the auth_mechanism Bearer",
		},
		{
			name: "Headers with a value not a string", mechanism: "Headers",
			field:   `{"x-api-key": "s3cr3t", "x-retries": 12345}`,
			wantErr: `the Headers secret with a value of header "x-retries" that is not a string`,
		},
		{
			name: "an auth mechanism the provider does not know", mechanism: "Digest",
			field:   `"s3cr3t"`,
			wantErr: `the API returned the auth_mechanism "Digest", which is not one of`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"key": "billing", "auth_mechanism": "` + tt.mechanism + `"`
			if tt.field != "" {
				body += `, "secret": ` + tt.field
			}
			var read ProxyConfigRead
			if err := json.Unmarshal([]byte(body+"}"), &read); err != nil {
				t.Fatalf("decoding %s: %v", body, err)
			}
			var model proxyConfigModel

			err := model.fromProxyConfigRead(&read, known)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("fromProxyConfigRead error = %v, want one containing %q", err,
						tt.wantErr)
				}
				for _, secret := range []string{"s3cr3t", "12345"} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("fromProxyConfigRead error = %q, want it without %q", err,
							secret)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("fromProxyConfigRead error = %v", err)
			}
			if got := model.AuthMechanism.ValueString(); got != tt.mechanism {
				t.Errorf("auth_mechanism = %q, want %q", got, tt.mechanism)
			}
			if !reflect.DeepEqual(model.AuthSecret, tt.want) {
				t.Errorf("auth_secret = %+v, want %+v", model.AuthSecret, tt.want)
			}
		})
	}
}

// TestSecretOfEachAuthMechanism checks the secret that a create and an update send
// for each auth mechanism: the attribute of auth_secret that it names, as a string
// for Bearer and Basic and as an object of header values for Headers.
func TestSecretOfEachAuthMechanism(t *testing.T) {
	secret := &authSecretModel{
		Bearer: types.StringValue("example-token"),
		Basic:  types.StringValue("user:password"),
		Headers: map[string]types.String{
			"x-api-key": types.StringValue("example-key"),
			"x-tenant":  types.StringValue("acme"),
		},
	}
	tests := []struct {
		name, mechanism string
		secret          *authSecretModel
		want            string
	}{
		{name: "Bearer", mechanism: "Bearer", secret: secret, want: `"example-token"`},
		{name: "Basic", mechanism: "Basic", secret: secret, want: `"user:password"`},
		{
			name: "Headers", mechanism: "Headers", secret: secret,
			want: `{"x-api-key": "example-key", "x-tenant": "acme"}`,
		},
		{
			name: "Headers without headers", mechanism: "Headers", secret: &authSecretModel{},
			want: `{}`,
		},
		{name: "no auth_secret", mechanism: "Bearer", secret: nil, want: `null`},
		{name: "unknown auth mechanism", mechanism: "Digest", secret: secret, want: `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := proxyConfigModel{
				Key: types.StringValue("billing"), Name: types.StringValue("Billing"),
				AuthMechanism: types.StringValue(tt.mechanism), AuthSecret: tt.secret,
			}

			created, err := model.toProxyConfigCreate(t.Context())
			if err != nil {
				t.Fatalf("toProxyConfigCreate error = %v", err)
			}
			patch, err := model.toProxyConfigPatch(t.Context(), nil)
			if err != nil {
				t.Fatalf("toProxyConfigPatch error = %v", err)
			}

			wantJSON(t, "the create's secret", created.Secret, tt.want)
			wantJSON(t, "the update's secret", patch.Secret, tt.want)
			if created.AuthMechanism != tt.mechanism || patch.AuthMechanism != tt.mechanism {
				t.Errorf("auth_mechanism = %q and %q, want %q", created.AuthMechanism,
					patch.AuthMechanism, tt.mechanism)
			}
		})
	}
}

// wantJSON fails the test unless value encodes to the JSON want.
func wantJSON(t *testing.T, what string, value any, want string) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encoding %s: %v", what, err)
	}
	var got, wanted any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wanted) {
		t.Errorf("%s = %s, want %s", what, encoded, want)
	}
}
