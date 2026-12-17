package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// setProviderEnv sets the provider's environment variables to env for the rest of
// the test, and unsets the ones env leaves out. An empty value in env stays set.
func setProviderEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{"PERMITIO_API_KEY", "PERMITIO_API_URL", "PERMITIO_TIMEOUT",
		"PERMITIO_PROJECT", "PERMITIO_ENVIRONMENT"} {
		value, ok := env[name]
		if !ok {
			setOrUnsetEnv(t, name, "")
			continue
		}
		t.Setenv(name, value)
	}
}

// TestProviderSettingsPrecedence checks where each provider setting comes from: the
// provider block, else its environment variable, else its default. An empty
// environment variable counts as unset, and the provider does not read an
// environment variable whose setting the block sets.
func TestProviderSettingsPrecedence(t *testing.T) {
	const (
		blockKey = "block-key"
		envKey   = "env-key"
		blockURL = "https://block.example.com"
		envURL   = "http://env.example.com:8080"
	)
	block := PermitProviderModel{
		ApiKey:      types.StringValue(blockKey),
		ApiUrl:      types.StringValue(blockURL),
		Timeout:     types.Int64Value(30),
		Project:     types.StringValue("block-project"),
		Environment: types.StringValue("block-environment"),
	}
	keyOnly := PermitProviderModel{
		ApiKey:  types.StringValue(blockKey),
		ApiUrl:  types.StringNull(),
		Timeout: types.Int64Null(),
	}
	empty := PermitProviderModel{
		ApiKey:  types.StringNull(),
		ApiUrl:  types.StringNull(),
		Timeout: types.Int64Null(),
	}
	fromEnv := map[string]string{
		"PERMITIO_API_KEY":     envKey,
		"PERMITIO_API_URL":     envURL,
		"PERMITIO_TIMEOUT":     "45",
		"PERMITIO_PROJECT":     "env-project",
		"PERMITIO_ENVIRONMENT": "env-environment",
	}
	emptyEnv := map[string]string{"PERMITIO_API_KEY": "", "PERMITIO_API_URL": "",
		"PERMITIO_TIMEOUT": "", "PERMITIO_PROJECT": "", "PERMITIO_ENVIRONMENT": ""}
	blockSettings := providerSettings{apiKey: blockKey, apiURL: blockURL,
		timeout: 30 * time.Second,
		project: setting{value: "block-project", source: "project", attribute: "project"},
		environment: setting{value: "block-environment", source: "environment",
			attribute: "environment"}}
	tests := []struct {
		name  string
		block PermitProviderModel
		env   map[string]string
		want  providerSettings
	}{
		{
			name: "block wins over environment", block: block, env: fromEnv,
			want: blockSettings,
		},
		{
			name: "environment when the block leaves the settings out", block: empty,
			env: fromEnv,
			want: providerSettings{apiKey: envKey, apiURL: envURL, timeout: 45 * time.Second,
				project: setting{value: "env-project", source: "PERMITIO_PROJECT",
					attribute: "project"},
				environment: setting{value: "env-environment",
					source: "PERMITIO_ENVIRONMENT", attribute: "environment"}},
		},
		{
			name: "defaults when neither sets them", block: keyOnly,
			want: providerSettings{apiKey: blockKey, apiURL: DefaultApiUrl,
				timeout: DefaultTimeout},
		},
		{
			name: "empty environment variables count as unset", block: keyOnly, env: emptyEnv,
			want: providerSettings{apiKey: blockKey, apiURL: DefaultApiUrl,
				timeout: DefaultTimeout},
		},
		{
			name: "block wins over empty environment variables", block: block, env: emptyEnv,
			want: blockSettings,
		},
		{
			name: "largest timeout that fits in a time.Duration", block: keyOnly,
			env: map[string]string{"PERMITIO_TIMEOUT": strconv.FormatInt(maxTimeoutSeconds, 10)},
			want: providerSettings{apiKey: blockKey, apiURL: DefaultApiUrl,
				timeout: time.Duration(maxTimeoutSeconds) * time.Second},
		},
		{
			name: "trailing slash and upper-case scheme in the block", block: PermitProviderModel{
				ApiKey:  types.StringValue(blockKey),
				ApiUrl:  types.StringValue("HTTPS://block.example.com/"),
				Timeout: types.Int64Null(),
			},
			want: providerSettings{apiKey: blockKey, apiURL: blockURL, timeout: DefaultTimeout},
		},
		{
			name: "trailing slash and mixed-case scheme in the environment", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "Http://env.example.com:8080/"},
			want: providerSettings{apiKey: blockKey, apiURL: envURL, timeout: DefaultTimeout},
		},
		{
			name:  "invalid environment variables are ignored when the block sets them",
			block: block,
			env: map[string]string{"PERMITIO_API_URL": "not a URL",
				"PERMITIO_TIMEOUT": "soon"},
			want: blockSettings,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setProviderEnv(t, tt.env)

			got, diags := resolveSettings(tt.block)

			if diags.HasError() {
				t.Fatalf("resolveSettings() diagnostics = %v, want none", diags)
			}
			if got != tt.want {
				t.Errorf("resolveSettings() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestProviderSettingsErrors checks that a missing API key and an environment
// variable the provider cannot use each give one error that names both the
// provider block argument and the environment variable.
func TestProviderSettingsErrors(t *testing.T) {
	keyOnly := PermitProviderModel{
		ApiKey:  types.StringValue("block-key"),
		ApiUrl:  types.StringNull(),
		Timeout: types.Int64Null(),
	}
	noKey := PermitProviderModel{
		ApiKey:  types.StringNull(),
		ApiUrl:  types.StringNull(),
		Timeout: types.Int64Null(),
	}
	emptyKey := PermitProviderModel{
		ApiKey:  types.StringValue(""),
		ApiUrl:  types.StringNull(),
		Timeout: types.Int64Null(),
	}
	missingKey := []string{"Missing Permit.io API key", "api_key", "PERMITIO_API_KEY"}
	badURL := []string{"PERMITIO_API_URL", "api_url", "absolute http or https URL"}
	urlWith := func(part string) []string {
		return []string{"PERMITIO_API_URL", "api_url", "which has " + part + ".",
			"only the scheme and host of the API"}
	}
	badTimeout := []string{"PERMITIO_TIMEOUT", "timeout", "from 1 to 9223372036"}
	tests := []struct {
		name  string
		block PermitProviderModel
		env   map[string]string
		want  []string
	}{
		{name: "no API key anywhere", block: noKey, want: missingKey},
		{
			name: "empty PERMITIO_API_KEY", block: noKey,
			env: map[string]string{"PERMITIO_API_KEY": ""}, want: missingKey,
		},
		{
			name: "empty api_key in the block", block: emptyKey,
			env: map[string]string{"PERMITIO_API_KEY": "env-key"}, want: missingKey,
		},
		{
			name: "PERMITIO_API_URL without a scheme", block: keyOnly,
			env: map[string]string{"PERMITIO_API_URL": "api.permit.io"}, want: badURL,
		},
		{
			name: "PERMITIO_API_URL with another scheme", block: keyOnly,
			env: map[string]string{"PERMITIO_API_URL": "ftp://api.permit.io"}, want: badURL,
		},
		{
			name: "PERMITIO_API_URL without a host", block: keyOnly,
			env: map[string]string{"PERMITIO_API_URL": "https://"}, want: badURL,
		},
		{
			name: "PERMITIO_API_URL with a port and no host", block: keyOnly,
			env: map[string]string{"PERMITIO_API_URL": "https://:8080"}, want: badURL,
		},
		{
			name: "PERMITIO_API_URL with a path", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "https://proxy.example.com/permit"},
			want: urlWith("a path"),
		},
		{
			name: "PERMITIO_API_URL with two trailing slashes", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "https://api.permit.io//"},
			want: urlWith("a path"),
		},
		{
			name: "PERMITIO_API_URL with a query", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "https://api.permit.io?region=eu"},
			want: urlWith("a query"),
		},
		{
			name: "PERMITIO_API_URL with an empty query", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "https://api.permit.io/?"},
			want: urlWith("a query"),
		},
		{
			name: "PERMITIO_API_URL with a fragment", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "https://api.permit.io#top"},
			want: urlWith("a fragment"),
		},
		{
			name: "PERMITIO_API_URL with an empty fragment", block: keyOnly,
			env:  map[string]string{"PERMITIO_API_URL": "https://api.permit.io/#"},
			want: urlWith("a fragment"),
		},
		{
			name: "PERMITIO_API_URL with user information", block: keyOnly,
			// A fake password, in the user information the provider must refuse.
			env: map[string]string{ //nolint:gosec // G101
				"PERMITIO_API_URL": "https://user:pass@api.permit.io",
			},
			want: urlWith("user information"),
		},
		{
			name: "api_url with a path in the block", block: PermitProviderModel{
				ApiKey: types.StringValue("block-key"), ApiUrl: types.StringValue("https://h/base"),
				Timeout: types.Int64Null(),
			},
			want: []string{"Invalid Permit.io API URL", "api_url", "which has a path."},
		},
		{
			name: "PERMITIO_TIMEOUT of 0", block: keyOnly,
			env: map[string]string{"PERMITIO_TIMEOUT": "0"}, want: badTimeout,
		},
		{
			name: "negative PERMITIO_TIMEOUT", block: keyOnly,
			env: map[string]string{"PERMITIO_TIMEOUT": "-5"}, want: badTimeout,
		},
		{
			name: "PERMITIO_TIMEOUT with a unit", block: keyOnly,
			env: map[string]string{"PERMITIO_TIMEOUT": "10s"}, want: badTimeout,
		},
		{
			name: "PERMITIO_TIMEOUT too large for a time.Duration", block: keyOnly,
			env: map[string]string{"PERMITIO_TIMEOUT": "9223372037"}, want: badTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setProviderEnv(t, tt.env)

			_, diags := resolveSettings(tt.block)

			errs := diags.Errors()
			if len(errs) != 1 {
				t.Fatalf("resolveSettings() errors = %v, want exactly one", errs)
			}
			message := errs[0].Summary() + ": " + errs[0].Detail()
			for _, want := range tt.want {
				if !strings.Contains(message, want) {
					t.Errorf("error = %q, want it to contain %q", message, want)
				}
			}
		})
	}
}

// TestProviderSettingsWarnAboutPlainHTTP checks that an http API URL of a host other
// than this machine gives a warning, since the provider would send the API key to
// it unencrypted, and that an https URL or an http URL of a loopback host gives
// none.
func TestProviderSettingsWarnAboutPlainHTTP(t *testing.T) {
	tests := []struct {
		name    string
		setting string
		url     string
		warn    bool
	}{
		{name: "remote host", setting: "api_url", url: "http://api.permit.io", warn: true},
		{
			name: "remote IP address", setting: "PERMITIO_API_URL", url: "http://10.0.0.5:7000/",
			warn: true,
		},
		{
			name: "upper-case HTTP to a remote host", setting: "PERMITIO_API_URL",
			url: "HTTP://pdp.example.com", warn: true,
		},
		{name: "https", setting: "api_url", url: "https://api.permit.io"},
		{name: "https in the environment", setting: "PERMITIO_API_URL", url: "https://h:8443"},
		{name: "localhost", setting: "api_url", url: "http://localhost:7000"},
		{name: "upper-case localhost", setting: "PERMITIO_API_URL", url: "HTTP://LocalHost/"},
		{name: "127.0.0.1", setting: "PERMITIO_API_URL", url: "http://127.0.0.1:7000"},
		{name: "another IPv4 loopback address", setting: "api_url", url: "http://127.8.9.10"},
		{name: "IPv6 loopback address", setting: "api_url", url: "http://[::1]:7000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			block := PermitProviderModel{
				ApiKey: types.StringValue("block-key"), ApiUrl: types.StringNull(),
				Timeout: types.Int64Null(),
			}
			env := map[string]string{}
			if tt.setting == "api_url" {
				block.ApiUrl = types.StringValue(tt.url)
			} else {
				env["PERMITIO_API_URL"] = tt.url
			}
			setProviderEnv(t, env)

			_, diags := resolveSettings(block)

			if diags.HasError() {
				t.Fatalf("resolveSettings() diagnostics = %v, want no error", diags)
			}
			warnings := diags.Warnings()
			if !tt.warn {
				if len(warnings) != 0 {
					t.Errorf("resolveSettings() warnings = %v, want none", warnings)
				}
				return
			}
			if len(warnings) != 1 {
				t.Fatalf("resolveSettings() warnings = %v, want exactly one", warnings)
			}
			message := warnings[0].Summary() + ": " + warnings[0].Detail()
			for _, want := range []string{tt.setting + " is " + fmt.Sprintf("%q", tt.url),
				"unencrypted", "https"} {
				if !strings.Contains(message, want) {
					t.Errorf("warning = %q, want it to contain %q", message, want)
				}
			}
		})
	}
}

// TestPlainHTTPWarningRedactsAPIKeys checks that the warning about an http API URL
// does not show an API key put in the URL's host.
func TestPlainHTTPWarningRedactsAPIKeys(t *testing.T) {
	const permitKey = "permit_key_FAKEhost0123456789"
	setProviderEnv(t, map[string]string{"PERMITIO_API_URL": "http://" + permitKey + ".example.com"})

	_, diags := resolveSettings(PermitProviderModel{
		ApiKey: types.StringValue("block-key"), ApiUrl: types.StringNull(),
		Timeout: types.Int64Null(),
	})

	warnings := diags.Warnings()
	if len(warnings) != 1 {
		t.Fatalf("resolveSettings() warnings = %v, want exactly one", warnings)
	}
	detail := warnings[0].Detail()
	if !strings.Contains(detail, `"http://[REDACTED].example.com"`) ||
		strings.Contains(detail, permitKey) {
		t.Errorf("warning detail = %q, want the URL with the API key redacted", detail)
	}
}

// TestAPIURLErrorsRedactAPIKeys puts an API key in PERMITIO_API_URL and in the
// provider block's api_url, as a user who swaps the API key and URL settings
// would, and checks that the error about the URL does not show it.
func TestAPIURLErrorsRedactAPIKeys(t *testing.T) {
	const permitKey = "permit_key_FAKEurl0123456789"
	envURLErrors := func(apiKey, url string) func(t *testing.T) diag.Diagnostics {
		return func(t *testing.T) diag.Diagnostics {
			setProviderEnv(t, map[string]string{"PERMITIO_API_URL": url})
			_, diags := resolveSettings(PermitProviderModel{
				ApiKey: types.StringValue(apiKey), ApiUrl: types.StringNull(),
				Timeout: types.Int64Null(),
			})
			return diags
		}
	}
	blockURLErrors := func(url string) func(t *testing.T) diag.Diagnostics {
		return func(t *testing.T) diag.Diagnostics {
			var resp validator.StringResponse
			apiURLValidator{}.ValidateString(t.Context(), validator.StringRequest{
				Path: path.Root("api_url"), ConfigValue: types.StringValue(url),
			}, &resp)
			return resp.Diagnostics
		}
	}
	tests := []struct {
		name   string
		errors func(t *testing.T) diag.Diagnostics
		key    string
		want   string
	}{
		{
			name:   "permit_key_ value in PERMITIO_API_URL",
			errors: envURLErrors("block-key", permitKey),
			key:    permitKey,
			want:   `PERMITIO_API_URL is "[REDACTED]", which is not an absolute http`,
		},
		{
			name:   "the provider's API key in PERMITIO_API_URL",
			errors: envURLErrors(mockpermit.APIKey, mockpermit.APIKey),
			key:    mockpermit.APIKey,
			want:   `PERMITIO_API_URL is "[REDACTED]", which is not an absolute http`,
		},
		{
			name:   "permit_key_ value in api_url",
			errors: blockURLErrors(permitKey),
			key:    permitKey,
			want:   `api_url is "[REDACTED]", which is not an absolute http`,
		},
		{
			name:   "permit_key_ value in the path of api_url",
			errors: blockURLErrors("https://api.permit.io/" + permitKey),
			key:    permitKey,
			want:   `api_url is "https://api.permit.io/[REDACTED]", which has a path.`,
		},
		{
			name: "the provider's API key in the query of PERMITIO_API_URL",
			errors: envURLErrors(mockpermit.APIKey,
				"https://api.permit.io?key="+mockpermit.APIKey),
			key:  mockpermit.APIKey,
			want: `PERMITIO_API_URL is "https://api.permit.io?key=[REDACTED]", which has a query.`,
		},
		{
			name:   "permit_key_ value in a URL without a scheme in api_url",
			errors: blockURLErrors("api.permit.io/" + permitKey),
			key:    permitKey,
			want:   `api_url is "api.permit.io/[REDACTED]", which is not an absolute http`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := tt.errors(t).Errors()
			if len(errs) != 1 {
				t.Fatalf("errors = %v, want exactly one", errs)
			}
			detail := errs[0].Detail()
			if !strings.Contains(detail, tt.want) {
				t.Errorf("error detail = %q, want it to contain %q", detail, tt.want)
			}
			if strings.Contains(detail, tt.key) {
				t.Errorf("error detail = %q, want it without the API key", detail)
			}
		})
	}
}

// unusedAPI starts a server that fails the test on every request, for an API URL
// the provider must not use.
func unusedAPI(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s to an API URL the provider must not use",
			r.Method, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// TestConfigureRequiresAPIKey checks that Configure fails, without sending a
// request, when no API key is set and PERMITIO_API_KEY is empty.
func TestConfigureRequiresAPIKey(t *testing.T) {
	setProviderEnv(t, map[string]string{
		"PERMITIO_API_KEY": "",
		"PERMITIO_API_URL": unusedAPI(t),
	})

	configureError(t, "api_key", "PERMITIO_API_KEY")
}

// TestConfigureRejectsUnknownSettings checks that Configure fails, without sending a
// request, when the provider block sets a setting to a value Terraform does not
// know yet, even though the setting's environment variable is set.
func TestConfigureRejectsUnknownSettings(t *testing.T) {
	tests := []struct {
		attribute, envVar string
		valueType         tftypes.Type
	}{
		{"api_url", "PERMITIO_API_URL", tftypes.String},
		{"api_key", "PERMITIO_API_KEY", tftypes.String},
		{"timeout", "PERMITIO_TIMEOUT", tftypes.Number},
		{"project", "PERMITIO_PROJECT", tftypes.String},
		{"environment", "PERMITIO_ENVIRONMENT", tftypes.String},
	}
	for _, tt := range tests {
		t.Run(tt.attribute, func(t *testing.T) {
			setProviderEnv(t, map[string]string{
				"PERMITIO_API_KEY":     "env-key",
				"PERMITIO_API_URL":     unusedAPI(t),
				"PERMITIO_TIMEOUT":     "5",
				"PERMITIO_PROJECT":     "proj",
				"PERMITIO_ENVIRONMENT": "env",
			})

			resp := configureBlock(t, map[string]tftypes.Value{
				tt.attribute: tftypes.NewValue(tt.valueType, tftypes.UnknownValue),
			})

			errs := resp.Diagnostics.Errors()
			if len(errs) != 1 {
				t.Fatalf("Configure() errors = %v, want exactly one", errs)
			}
			for _, want := range []string{tt.attribute, tt.envVar, "not known yet"} {
				if !strings.Contains(errs[0].Detail(), want) {
					t.Errorf("error detail = %q, want it to contain %q", errs[0].Detail(), want)
				}
			}
			if resp.ResourceData != nil || resp.DataSourceData != nil {
				t.Error("Configure() failed but set the client, want none")
			}
		})
	}
}

// TestProviderBlockOverridesEnvironment runs Terraform with a provider block that
// sets every setting while the environment variables name another API, another key
// and a timeout that is not a number: the requests go to the block's API with the
// block's key.
func TestProviderBlockOverridesEnvironment(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	setProviderEnv(t, map[string]string{
		"PERMITIO_API_KEY": "env-key",
		"PERMITIO_API_URL": unusedAPI(t),
		"PERMITIO_TIMEOUT": "soon",
	})
	config := fmt.Sprintf(`
provider "permitio" {
  api_url = %q
  api_key = %q
  timeout = 30
}

resource "permitio_tenant" "test" {
  key  = "acme"
  name = "Acme"
}
`, m.URL, mockpermit.APIKey)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{{
			Config: config,
			Check:  resource.TestCheckResourceAttr("permitio_tenant.test", "key", "acme"),
		}},
	})

	scopeRequests := m.Requests(http.MethodGet, apiKeyScopePath)
	if len(scopeRequests) == 0 {
		t.Fatal("the block's API got no API key scope request")
	}
	for _, r := range scopeRequests {
		if got, want := r.Header.Get("Authorization"), "Bearer "+mockpermit.APIKey; got != want {
			t.Errorf("scope request Authorization = %q, want %q", got, want)
		}
	}
}

// TestProviderBlockValidation checks that Terraform rejects an api_url that is not
// an absolute http or https URL and a timeout below 1 or too large for a
// time.Duration while validating the provider block, before the provider sends a
// request.
func TestProviderBlockValidation(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	tenant := `
resource "permitio_tenant" "test" {
  key  = "acme"
  name = "Acme"
}
`
	badTimeout := regexp.MustCompile(`timeout\s+value\s+must\s+be\s+between\s+1\s+and\s+9223372036`)
	tests := []struct {
		name     string
		argument string
		want     *regexp.Regexp
	}{
		{
			name: "api_url without a scheme", argument: `api_url = "api.permit.io"`,
			want: regexp.MustCompile(`Invalid Permit\.io API URL`),
		},
		{
			name: "api_url with another scheme", argument: `api_url = "ftp://api.permit.io"`,
			want: regexp.MustCompile(`Invalid Permit\.io API URL`),
		},
		{
			name: "api_url with a path", argument: `api_url = "https://api.permit.io/v2"`,
			want: regexp.MustCompile(`(?s)Invalid Permit\.io API URL.*has\s+a\s+path`),
		},
		{
			name: "api_url with a query", argument: `api_url = "https://api.permit.io?a=b"`,
			want: regexp.MustCompile(`(?s)Invalid Permit\.io API URL.*has\s+a\s+query`),
		},
		{
			name: "api_url with a fragment", argument: `api_url = "https://api.permit.io#a"`,
			want: regexp.MustCompile(`(?s)Invalid Permit\.io API URL.*has\s+a\s+fragment`),
		},
		{name: "timeout of 0", argument: `timeout = 0`, want: badTimeout},
		{
			name: "empty project", argument: `project = ""`,
			want: regexp.MustCompile(`project\s+string\s+length\s+must\s+be\s+at\s+least\s+1`),
		},
		{
			name: "empty environment", argument: `environment = ""`,
			want: regexp.MustCompile(
				`environment\s+string\s+length\s+must\s+be\s+at\s+least\s+1`),
		},
		{
			name: "timeout too large for a time.Duration", argument: `timeout = 9223372037`,
			want: badTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      "provider \"permitio\" {\n  " + tt.argument + "\n}\n" + tenant,
					ExpectError: tt.want,
				}},
			})
		})
	}

	if got := m.Requests(http.MethodGet, apiKeyScopePath); len(got) != 0 {
		t.Errorf("API key scope requests = %d, want none: validation must fail first",
			len(got))
	}
}
