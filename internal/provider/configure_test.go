package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-log/tflogtest"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// configure runs the provider's Configure with an empty provider block, so the
// API URL, key and timeout come from the environment.
func configure(t *testing.T) *fwprovider.ConfigureResponse {
	t.Helper()
	return configureBlock(t, nil)
}

// configureBlock runs the provider's Configure with a provider block that sets the
// attributes in block and leaves the others out.
func configureBlock(t *testing.T, block map[string]tftypes.Value) *fwprovider.ConfigureResponse {
	t.Helper()
	return configureInContext(t.Context(), t, block)
}

// configureInContext is configureBlock with ctx as Configure's context, such as one
// that holds a test logger.
func configureInContext(
	ctx context.Context, t *testing.T, block map[string]tftypes.Value,
) *fwprovider.ConfigureResponse {
	t.Helper()
	p := New("test")()
	var schemaResp fwprovider.SchemaResponse
	p.Schema(ctx, fwprovider.SchemaRequest{}, &schemaResp)
	values := map[string]tftypes.Value{
		"api_url":     tftypes.NewValue(tftypes.String, nil),
		"api_key":     tftypes.NewValue(tftypes.String, nil),
		"timeout":     tftypes.NewValue(tftypes.Number, nil),
		"project":     tftypes.NewValue(tftypes.String, nil),
		"environment": tftypes.NewValue(tftypes.String, nil),
	}
	maps.Copy(values, block)
	config := tfsdk.Config{
		Schema: schemaResp.Schema,
		Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), values),
	}
	resp := &fwprovider.ConfigureResponse{}
	p.Configure(ctx, fwprovider.ConfigureRequest{Config: config}, resp)
	return resp
}

// configuredClient runs Configure and returns the SDK client it gives resources.
func configuredClient(t *testing.T) *permit.Client {
	t.Helper()
	resp := configure(t)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Configure() diagnostics = %v, want none", resp.Diagnostics)
	}
	data, ok := resp.ResourceData.(*providerdata.Data)
	if !ok {
		t.Fatalf("Configure() ResourceData is %T, want *providerdata.Data", resp.ResourceData)
	}
	if resp.DataSourceData != data {
		t.Errorf("Configure() DataSourceData = %v, want the ResourceData, %v",
			resp.DataSourceData, data)
	}
	return data.Client
}

// TestConfigureResolvesScopeOnce creates 50 tenants at once through the client
// Configure hands to resources, as a parallel apply does. The API key scope is
// read once, in Configure, which hands resources a client that already has it, so
// the SDK never reads it again.
func TestConfigureResolvesScopeOnce(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Tenants)
	client := configuredClient(t)
	const creates = 50

	var wg sync.WaitGroup
	errs := make(chan error, creates)
	for i := range creates {
		wg.Go(func() {
			key := fmt.Sprintf("tenant-%d", i)
			if _, err := client.Tenants.Create(t.Context(),
				models.TenantCreate{Key: key, Name: key}); err != nil {
				errs <- fmt.Errorf("creating %s: %w", key, err)
			}
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
	if got := len(m.Requests(http.MethodGet, apiKeyScopePath)); got != 1 {
		t.Errorf("API key scope requests = %d, want 1", got)
	}
	posts := m.Requests(http.MethodPost, "/v2/facts/"+mockpermit.ProjectID+"/"+
		mockpermit.EnvironmentID+"/tenants")
	if len(posts) != creates {
		t.Errorf("tenant creates = %d, want %d", len(posts), creates)
	}
	for _, r := range append(m.Requests(http.MethodGet, apiKeyScopePath), posts...) {
		if got := r.Header.Get("User-Agent"); got != "terraform-provider-permitio/test" {
			t.Errorf("%s %s User-Agent = %q, want %q", r.Method, r.Path, got,
				"terraform-provider-permitio/test")
			break
		}
	}
}

// scopeServer points the provider at a fake API that serves only the API key
// scope. It answers the first scope requests with replies, in order, and later ones
// with a scope, and it counts them.
func scopeServer(t *testing.T, replies ...func(w http.ResponseWriter)) *atomic.Int32 {
	t.Helper()
	var count atomic.Int32
	startScopeServer(t, httptest.NewServer(scopeHandler(t, &count,
		func(w http.ResponseWriter, n int) {
			if n <= len(replies) {
				replies[n-1](w)
				return
			}
			writeScope(w)
		})))
	return &count
}

// failingScopeServer is scopeServer that answers every scope request with reply,
// however many times the provider retries it.
func failingScopeServer(t *testing.T, reply func(w http.ResponseWriter)) *atomic.Int32 {
	t.Helper()
	var count atomic.Int32
	startScopeServer(t, httptest.NewServer(scopeHandler(t, &count,
		func(w http.ResponseWriter, _ int) { reply(w) })))
	return &count
}

// tlsScopeServer is scopeServer without replies, over https. Until the test ends,
// it replaces http.DefaultTransport, which the provider's requests go through,
// with a transport that trusts the server's certificate.
func tlsScopeServer(t *testing.T) *atomic.Int32 {
	t.Helper()
	var count atomic.Int32
	server := httptest.NewTLSServer(scopeHandler(t, &count,
		func(w http.ResponseWriter, _ int) { writeScope(w) }))
	startScopeServer(t, server)
	defaultTransport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = defaultTransport })
	return &count
}

// startScopeServer points the provider at server, with a fake API key, and closes
// server when the test ends.
func startScopeServer(t *testing.T, server *httptest.Server) {
	t.Helper()
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
	t.Setenv("PERMITIO_API_KEY", "fake-key")
}

// scopeHandler serves only the API key scope: it answers the nth scope request,
// counted in count, with answer, and fails the test on any other request.
func scopeHandler(
	t *testing.T, count *atomic.Int32, answer func(w http.ResponseWriter, n int),
) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != apiKeyScopePath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		answer(w, int(count.Add(1)))
	})
}

// writeScope answers with the API key scope of an environment-level key.
func writeScope(w http.ResponseWriter) {
	_, _ = io.WriteString(w, fakeScopeJSON)
}

// configureError runs Configure, checks that it failed without handing resources a
// client, and returns the error detail after checking that it contains every
// string in want and not the SDK's ContextError.
func configureError(t *testing.T, want ...string) string {
	t.Helper()
	return configureBlockError(t, nil, want...)
}

// configureBlockError is configureError with a provider block that sets the
// attributes in block.
func configureBlockError(t *testing.T, block map[string]tftypes.Value, want ...string) string {
	t.Helper()
	return checkConfigureError(t, configureBlock(t, block), want...)
}

// checkConfigureError checks resp, the response of Configure, as configureError
// does, and returns the error detail.
func checkConfigureError(t *testing.T, resp *fwprovider.ConfigureResponse, want ...string) string {
	t.Helper()
	if !resp.Diagnostics.HasError() {
		t.Fatal("Configure() has no error, want one")
	}
	if resp.ResourceData != nil || resp.DataSourceData != nil {
		t.Error("Configure() failed but set the client, want none")
	}
	detail := resp.Diagnostics.Errors()[0].Detail()
	for _, w := range want {
		if !strings.Contains(detail, w) {
			t.Errorf("error detail = %q, want it to contain %q", detail, w)
		}
	}
	if strings.Contains(detail, "ContextError") {
		t.Errorf("error detail = %q, want the API's answer, not the SDK's ContextError",
			detail)
	}
	return detail
}

func TestConfigureFailsWithScopeError(t *testing.T) {
	const endOfPage = "END-OF-PAGE"
	largePage := "<html><body>" + strings.Repeat("<p>Bad gateway</p>", 200) + endOfPage +
		"</body></html>"
	tests := []struct {
		name  string
		reply func(w http.ResponseWriter)
		// retried is true for an answer that the provider sends the request again
		// for while the timeout leaves time, so that the number of requests depends
		// on the timeout and the retry delays.
		retried bool
		want    []string
		notWant []string
	}{
		{
			name: "rejected API key",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error_code":"UNAUTHORIZED",`+
					`"title":"Unauthorized","message":"Invalid API key"}`)
			},
			want: []string{apiKeyScopePath, "401 Unauthorized", "Invalid API key",
				"rejected the API key", "PERMITIO_API_KEY"},
		},
		{
			name: "error without a message",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, "access denied\n")
			},
			want: []string{apiKeyScopePath, "403 Forbidden", "access denied",
				"rejected the API key"},
		},
		{
			name: "error with an empty body",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusUnauthorized)
			},
			want: []string{apiKeyScopePath + ": 401 Unauthorized\n\n", "rejected the API key"},
		},
		{
			name: "validation error",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = io.WriteString(w, `{"detail":[{"loc":["header","authorization"],`+
					`"msg":"Field required","type":"missing"}]}`)
			},
			want: []string{apiKeyScopePath,
				"422 Unprocessable Entity: header.authorization: Field required"},
			notWant: []string{`"loc"`},
		},
		{
			name: "rate-limited API",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"message":"Too many requests"}`)
			},
			retried: true,
			want: []string{apiKeyScopePath, "429 Too Many Requests", "Too many requests",
				"busy or unavailable", "PERMITIO_TIMEOUT"},
			notWant: []string{"rejected the API key"},
		},
		{
			name: "unavailable API",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, "down for maintenance")
			},
			retried: true,
			want: []string{apiKeyScopePath, "503 Service Unavailable",
				"down for maintenance", "busy or unavailable", "PERMITIO_TIMEOUT"},
			notWant: []string{"rejected the API key"},
		},
		{
			name: "gateway timeout",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusGatewayTimeout)
			},
			retried: true,
			want: []string{apiKeyScopePath, "504 Gateway Timeout", "busy or unavailable",
				"PERMITIO_TIMEOUT"},
		},
		{
			name: "internal server error",
			reply: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"message":"Unexpected failure"}`)
			},
			want: []string{apiKeyScopePath, "500 Internal Server Error", "Unexpected failure",
				"failed to handle the request", "Try again later", "Permit.io support"},
			notWant: []string{"PERMITIO_TIMEOUT", "busy or unavailable", "rejected the API key"},
		},
		{
			name: "large HTML error page",
			reply: func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, largePage)
			},
			retried: true,
			want: []string{apiKeyScopePath, "502 Bad Gateway", "<p>Bad gateway</p>",
				"... (truncated)"},
			notWant: []string{endOfPage},
		},
		{
			name:    "scope that is not JSON",
			reply:   func(w http.ResponseWriter) { _, _ = io.WriteString(w, "not json") },
			want:    []string{apiKeyScopePath, "invalid character", "PERMITIO_API_URL"},
			notWant: []string{"rejected the API key", "busy or unavailable"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count := failingScopeServer(t, tt.reply)
			t.Setenv("PERMITIO_TIMEOUT", "1")

			detail := configureError(t, tt.want...)

			for _, notWant := range append(tt.notWant, "200 OK") {
				if strings.Contains(detail, notWant) {
					t.Errorf("error detail = %q, want no %q", detail, notWant)
				}
			}
			if got := count.Load(); !tt.retried && got != 1 {
				t.Errorf("scope requests = %d, want 1: the provider does not retry this "+
					"answer", got)
			}
		})
	}
}

// TestConfigureRedactsCredentialsInTheScopeError checks that the error of a failed
// API key scope read shows no API key or other credential, whether they come in
// the API's answer, in its message, or in the text of an error without an answer,
// and that an answer without a message is shown as the SDK redacts its own errors.
// The log entry in which Configure names the API URL and key shows none either.
func TestConfigureRedactsCredentialsInTheScopeError(t *testing.T) {
	tests := []struct {
		name string
		// setup points the provider at an API that fails the scope read.
		setup func(t *testing.T)
		want  []string
	}{
		{
			name: "answer without a message",
			setup: func(t *testing.T) {
				scopeServer(t, func(w http.ResponseWriter) {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, mockpermit.CredentialsBody)
				})
			},
			want: []string{"401 Unauthorized: " + mockpermit.RedactedCredentialsBody},
		},
		{
			name: "message with API keys",
			setup: func(t *testing.T) {
				scopeServer(t, func(w http.ResponseWriter) {
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"message":"The key `+mockpermit.APIKey+
						` is not permit_key_FAKEleaked0123"}`)
				})
			},
			want: []string{"403 Forbidden: The key [REDACTED] is not [REDACTED]"},
		},
		{
			name: "error without an answer, about a host name that holds an API key",
			setup: func(t *testing.T) {
				// Names in the .invalid domain never resolve, so the request gets no
				// answer. The API URL can have nothing but a host after the scheme.
				t.Setenv("PERMITIO_API_URL", "https://permit_key_FAKEleaked0123.invalid")
			},
			want: []string{apiKeyScopePath, "[REDACTED]"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)
			t.Setenv("PERMITIO_API_KEY", mockpermit.APIKey)
			t.Setenv("PERMITIO_TIMEOUT", "1")

			var logs bytes.Buffer
			resp := configureInContext(tflogtest.RootLogger(t.Context(), &logs), t, nil)

			detail := checkConfigureError(t, resp, tt.want...)
			entry := logEntry(t, &logs, "Instantiating Permit.io client")
			for _, credential := range mockpermit.Credentials {
				if strings.Contains(detail, credential) {
					t.Errorf("error detail = %q, want it without %q", detail, credential)
				}
				if strings.Contains(entry, credential) {
					t.Errorf("log entry = %s, want it without %q", entry, credential)
				}
			}
		})
	}
}

// logEntry returns, as JSON, the entry of logs, which tflogtest.RootLogger wrote,
// with this message.
func logEntry(t *testing.T, logs io.Reader, message string) string {
	t.Helper()
	entries, err := tflogtest.MultilineJSONDecode(logs)
	if err != nil {
		t.Fatalf("decoding the logs: %v", err)
	}
	for _, entry := range entries {
		if entry["@message"] == message {
			encoded, err := json.Marshal(entry)
			if err != nil {
				t.Fatalf("encoding the log entry %q: %v", message, err)
			}
			return string(encoded)
		}
	}
	t.Fatalf("the logs have no entry %q", message)
	return ""
}

// TestConfigureAcceptsKeysWithoutEnvironment checks that Configure hands resources
// a client without an environment, and without a project for a key without one,
// when the API key belongs to a project or an organization and no project or
// environment is set. A scope with an environment and no project, which the API
// does not send, counts as organization-level. The resources and data sources then
// fail on the missing environment instead of sending requests with an empty one.
func TestConfigureAcceptsKeysWithoutEnvironment(t *testing.T) {
	tests := []struct {
		name        string
		scope       string
		wantProject string
	}{
		{
			name:        "project-level key",
			scope:       `{"organization_id":"org","project_id":"proj"}`,
			wantProject: "proj",
		},
		{
			name:        "project-level key with an empty environment",
			scope:       `{"organization_id":"org","project_id":"proj","environment_id":""}`,
			wantProject: "proj",
		},
		{
			name:  "organization-level key",
			scope: `{"organization_id":"org","project_id":null,"environment_id":null}`,
		},
		{
			name:  "environment without a project",
			scope: `{"organization_id":"org","environment_id":"env"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count := scopeServer(t, func(w http.ResponseWriter) {
				_, _ = io.WriteString(w, tt.scope)
			})

			resp := configure(t)

			if len(resp.Diagnostics) != 0 {
				t.Fatalf("Configure() diagnostics = %v, want none", resp.Diagnostics)
			}
			data, ok := resp.ResourceData.(*providerdata.Data)
			if !ok {
				t.Fatalf("Configure() ResourceData is %T, want *providerdata.Data",
					resp.ResourceData)
			}
			want := os.Getenv("PERMITIO_API_URL") + "/v2/schema/" + tt.wantProject + "/"
			if got := data.API.SchemaURL(); got != want {
				t.Errorf("schema URL = %q, want %q", got, want)
			}
			if got := count.Load(); got != 1 {
				t.Errorf("scope requests = %d, want 1", got)
			}
		})
	}
}

// TestConfigureNormalizesAPIURL checks that Configure accepts an http or https API
// URL with a trailing "/" or a scheme in any letter case, from the provider block
// or from PERMITIO_API_URL: the SDK reads the API key scope from the server, and
// the provider's own requests get the URL with a lower-case scheme and no
// trailing "/". The server is on a loopback address, so an http URL gives no
// warning either.
func TestConfigureNormalizesAPIURL(t *testing.T) {
	tests := []struct {
		name  string
		https bool
		// form returns the server's URL as the user writes it.
		form func(serverURL string) string
	}{
		{
			name: "http with a trailing slash",
			form: func(u string) string { return u + "/" },
		},
		{
			name: "upper-case HTTP with a trailing slash",
			form: func(u string) string { return "HTTP" + strings.TrimPrefix(u, "http") + "/" },
		},
		{
			name: "https with a trailing slash", https: true,
			form: func(u string) string { return u + "/" },
		},
		{
			name: "upper-case HTTPS", https: true,
			form: func(u string) string { return "HTTPS" + strings.TrimPrefix(u, "https") },
		},
		{
			name: "mixed-case Https with a trailing slash", https: true,
			form: func(u string) string { return "Https" + strings.TrimPrefix(u, "https") + "/" },
		},
	}
	for _, tt := range tests {
		for _, setting := range []string{"api_url", "PERMITIO_API_URL"} {
			t.Run(tt.name+" in "+setting, func(t *testing.T) {
				var count *atomic.Int32
				if tt.https {
					count = tlsScopeServer(t)
				} else {
					count = scopeServer(t)
				}
				serverURL := os.Getenv("PERMITIO_API_URL")
				var block map[string]tftypes.Value
				if setting == "api_url" {
					block = map[string]tftypes.Value{
						"api_url": tftypes.NewValue(tftypes.String, tt.form(serverURL)),
					}
				} else {
					t.Setenv("PERMITIO_API_URL", tt.form(serverURL))
				}

				resp := configureBlock(t, block)

				if len(resp.Diagnostics) != 0 {
					t.Fatalf("Configure() diagnostics = %v, want none: the server is on a "+
						"loopback address", resp.Diagnostics)
				}
				if got := count.Load(); got != 1 {
					t.Errorf("scope requests = %d, want 1", got)
				}
				data, ok := resp.ResourceData.(*providerdata.Data)
				if !ok {
					t.Fatalf("Configure() ResourceData is %T, want *providerdata.Data",
						resp.ResourceData)
				}
				// The project and environment IDs of fakeScopeJSON.
				want := serverURL + "/v2/schema/proj/env"
				if got := data.API.SchemaURL(); got != want {
					t.Errorf("schema URL of the provider's own requests = %q, want %q", got, want)
				}
			})
		}
	}
}

// TestConfigureRejectsAPIURLParts checks that Configure fails, without sending a
// request, when api_url or PERMITIO_API_URL has a part after the host that the SDK
// cannot use, or user information.
func TestConfigureRejectsAPIURLParts(t *testing.T) {
	tests := []struct {
		name string
		// form returns the server's URL with the part added.
		form func(serverURL string) string
		want string
	}{
		{"path", func(u string) string { return u + "/permit" }, "which has a path."},
		{"query", func(u string) string { return u + "?region=eu" }, "which has a query."},
		{"fragment", func(u string) string { return u + "/#top" }, "which has a fragment."},
		{
			"user information",
			func(u string) string { return "http://user@" + strings.TrimPrefix(u, "http://") },
			"which has user information.",
		},
	}
	for _, tt := range tests {
		for _, setting := range []string{"api_url", "PERMITIO_API_URL"} {
			t.Run(tt.name+" in "+setting, func(t *testing.T) {
				setProviderEnv(t, map[string]string{"PERMITIO_API_KEY": "fake-key"})
				value := tt.form(unusedAPI(t))
				var block map[string]tftypes.Value
				if setting == "api_url" {
					block = map[string]tftypes.Value{
						"api_url": tftypes.NewValue(tftypes.String, value),
					}
				} else {
					t.Setenv("PERMITIO_API_URL", value)
				}

				configureBlockError(t, block, setting+" is ", tt.want)
			})
		}
	}
}

// TestConfigureFailsWhenTheSDKRejectsTheScope drives Configure into the branch
// where permit.New rejects the options it builds: the API key scope read succeeds
// with a project that holds a "/", which the SDK cannot put in a route, so it
// refuses to build the client. Configure then fails with the client-creation
// diagnostic, and the detail shows no API key.
func TestConfigureFailsWhenTheSDKRejectsTheScope(t *testing.T) {
	scopeServer(t, func(w http.ResponseWriter) {
		_, _ = io.WriteString(w,
			`{"organization_id":"org","project_id":"pro/j","environment_id":"env"}`)
	})
	t.Setenv("PERMITIO_API_KEY", mockpermit.APIKey)

	resp := configure(t)

	if !resp.Diagnostics.HasError() {
		t.Fatal("Configure() has no error, want the client-creation error")
	}
	if resp.ResourceData != nil || resp.DataSourceData != nil {
		t.Error("Configure() failed but set the client, want none")
	}
	diagnostic := resp.Diagnostics.Errors()[0]
	if got, want := diagnostic.Summary(), "Unable to create the Permit.io API client"; got != want {
		t.Errorf("error summary = %q, want %q", got, want)
	}
	detail := diagnostic.Detail()
	if !strings.Contains(detail, "WithScope") {
		t.Errorf("error detail = %q, want it to name the rejected option WithScope", detail)
	}
	if strings.Contains(detail, mockpermit.APIKey) {
		t.Errorf("error detail = %q, want it without the API key", detail)
	}
}

func TestConfigureFailsWhenAPIUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	t.Setenv("PERMITIO_API_URL", server.URL)
	t.Setenv("PERMITIO_API_KEY", "fake-key")
	t.Setenv("PERMITIO_TIMEOUT", "1")

	configureError(t, apiKeyScopePath, "dial tcp", "PERMITIO_API_URL")
}

// TestConfigureHintsAtTimeoutWhenScopeTimesOut checks that a scope read that gets
// no answer within the timeout fails with a hint to raise the timeout.
func TestConfigureHintsAtTimeoutWhenScopeTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
	t.Setenv("PERMITIO_API_KEY", "fake-key")
	t.Setenv("PERMITIO_TIMEOUT", "1")

	detail := configureError(t, apiKeyScopePath, "timed out", "Raise the timeout argument",
		"PERMITIO_TIMEOUT")

	if strings.Contains(detail, "api_key argument") {
		t.Errorf("error detail = %q, want no hint about the API key", detail)
	}
}

func TestConfigureRetriesRateLimitedScope(t *testing.T) {
	count := scopeServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	})

	configuredClient(t)

	if got := count.Load(); got != 2 {
		t.Errorf("scope requests = %d, want 2 (a 429, then its retry)", got)
	}
}

// TestConfigureAppliesTimeout checks that PERMITIO_TIMEOUT bounds the requests of
// the client Configure builds, retries and all.
func TestConfigureAppliesTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == apiKeyScopePath {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, fakeScopeJSON)
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	t.Setenv("PERMITIO_API_URL", server.URL)
	t.Setenv("PERMITIO_API_KEY", "fake-key")
	t.Setenv("PERMITIO_TIMEOUT", "1")
	client := configuredClient(t)

	start := time.Now()
	_, err := client.Tenants.Get(t.Context(), "acme")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Tenants.Get() of a request that never answers succeeded, want a timeout")
	}
	if elapsed > 3*time.Second {
		t.Errorf("Tenants.Get() returned after %s, want about the 1s timeout", elapsed)
	}
}
