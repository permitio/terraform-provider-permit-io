package apiclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// received is a request as the test server got it.
type received struct {
	method, path, query, authorization, contentType, body string
}

// answer is how the test server answers every request.
type answer struct {
	status int
	body   string
}

// newServer starts a server that records each request in got and answers it with
// reply, and returns a client of it with mockpermit's API key, in the project proj
// and the environment env.
func newServer(t *testing.T, reply answer, got *[]received) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the request body: %v", err)
		}
		*got = append(*got, received{
			method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery,
			authorization: r.Header.Get("Authorization"),
			contentType:   r.Header.Get("Content-Type"), body: string(body),
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(server.Close)
	return testClient(server.Client(), server.URL)
}

// testClient returns a client that sends its requests to url through httpClient,
// with mockpermit's API key, in the project proj and the environment env.
func testClient(httpClient *http.Client, url string) *Client {
	return New(Config{
		HTTPClient: httpClient, URL: url, Key: mockpermit.APIKey,
		ProjectID: "proj", EnvironmentID: "env",
	})
}

// nullable has a field that its JSON encoding keeps when it is nil, as an explicit
// null.
type nullable struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// TestDoSendsTheRequest checks the request Do sends for each kind of body: the
// method, the URL as given, the API key, the JSON content type with a body and
// none without one, and a body that keeps its explicit nulls. It also checks that
// the answer is decoded into out.
func TestDoSendsTheRequest(t *testing.T) {
	bearer := "Bearer " + mockpermit.APIKey
	tests := []struct {
		name   string
		method string
		body   any
		want   received
	}{
		{
			name: "no body", method: http.MethodGet,
			want: received{method: http.MethodGet, authorization: bearer},
		},
		{
			name: "struct with a null field", method: http.MethodPatch,
			body: nullable{Name: "billing"},
			want: received{method: http.MethodPatch, authorization: bearer,
				contentType: "application/json",
				body:        `{"name":"billing","description":null}`},
		},
		{
			name: "map with a null value", method: http.MethodPost,
			body: map[string]any{"attributes": nil},
			want: received{method: http.MethodPost, authorization: bearer,
				contentType: "application/json", body: `{"attributes":null}`},
		},
		{
			name: "array with a null", method: http.MethodPut,
			body: []any{"a", nil},
			want: received{method: http.MethodPut, authorization: bearer,
				contentType: "application/json", body: `["a",null]`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []received
			client := newServer(t, answer{http.StatusOK, `{"key": "billing", "extra": 1}`},
				&got)
			var out struct {
				Key string `json:"key"`
			}

			err := client.Do(t.Context(), tt.method, client.FactsURL("things")+"?a=b%2Fc",
				tt.body, &out)

			if err != nil {
				t.Fatalf("Do() error = %v", err)
			}
			want := tt.want
			want.path, want.query = "/v2/facts/proj/env/things", "a=b%2Fc"
			if len(got) != 1 || got[0] != want {
				t.Errorf("requests = %+v, want one: %+v", got, want)
			}
			if out.Key != "billing" {
				t.Errorf("decoded key = %q, want billing", out.Key)
			}
		})
	}
}

// TestDoSuccess checks the 2xx answers Do takes: each one succeeds, an empty body
// is not read when out is nil, and a 204 cannot be decoded into an out.
func TestDoSuccess(t *testing.T) {
	tests := []struct {
		name    string
		reply   answer
		decode  bool
		wantErr string
	}{
		{name: "200 decoded", reply: answer{http.StatusOK, `{}`}, decode: true},
		{name: "201 decoded", reply: answer{http.StatusCreated, `{}`}, decode: true},
		{name: "204 not decoded", reply: answer{http.StatusNoContent, ""}},
		{name: "200 not decoded", reply: answer{http.StatusOK, "not JSON"}},
		{
			name: "204 decoded", reply: answer{http.StatusNoContent, ""}, decode: true,
			wantErr: "decoding the answer to DELETE /v2/facts/proj/env/things: " +
				"unexpected end of JSON input",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []received
			client := newServer(t, tt.reply, &got)
			var out any
			if tt.decode {
				out = &map[string]any{}
			}

			err := client.Do(t.Context(), http.MethodDelete, client.FactsURL("things"), nil, out)

			if tt.wantErr == "" && err != nil {
				t.Errorf("Do() error = %v, want none", err)
			}
			if tt.wantErr != "" && (err == nil || err.Error() != tt.wantErr) {
				t.Errorf("Do() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestDoFailedAnswer checks the error of an answer that is not 2xx: an
// APIStatusError with the answer's status and its body without credentials, which
// matches common.ErrNotFound for 404 only.
func TestDoFailedAnswer(t *testing.T) {
	tests := []struct {
		status   int
		notFound bool
	}{
		{http.StatusMultipleChoices, false},
		{http.StatusBadRequest, false},
		{http.StatusForbidden, false},
		{http.StatusNotFound, true},
		{http.StatusConflict, false},
		{http.StatusUnprocessableEntity, false},
		{http.StatusInternalServerError, false},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			var got []received
			client := newServer(t, answer{tt.status, mockpermit.CredentialsBody}, &got)
			out := map[string]any{}

			err := client.Do(t.Context(), http.MethodGet, client.SchemaURL("things"), nil, &out)

			var statusErr *common.APIStatusError
			if !errors.As(err, &statusErr) || statusErr.StatusCode() != tt.status {
				t.Fatalf("Do() error = %#v, want an APIStatusError with status %d", err,
					tt.status)
			}
			if !strings.HasSuffix(err.Error(), mockpermit.RedactedCredentialsBody) {
				t.Errorf("Do() error = %q, want it to end with %q", err,
					mockpermit.RedactedCredentialsBody)
			}
			for _, credential := range mockpermit.Credentials {
				if strings.Contains(err.Error(), credential) {
					t.Errorf("Do() error = %q, want it without %q", err, credential)
				}
			}
			if got := errors.Is(err, common.ErrNotFound); got != tt.notFound {
				t.Errorf("errors.Is(%v, ErrNotFound) = %v, want %v", err, got, tt.notFound)
			}
			if len(out) != 0 {
				t.Errorf("Do() decoded the failed answer into %v", out)
			}
		})
	}
}

// TestDoMalformedAnswer answers 200 with bodies that cannot be decoded into out
// and hold credentials, and checks that Do fails with an error that names the
// request and shows nothing from the body.
func TestDoMalformedAnswer(t *testing.T) {
	const pin = "98765432101234"
	tests := map[string]struct{ body, want string }{
		"cut short": {body: strings.TrimSuffix(mockpermit.CredentialsBody, "}")},
		"wrong type": {
			body: `{"key": ["bearer-s3cr3t-value"]}`, want: `the field "key" is not a string`,
		},
		"not JSON": {body: "secret=bearer-s3cr3t-value"},
		"number too large for its field": {
			body: `{"pin": ` + pin + `}`, want: `the field "pin" is not a int32`,
		},
		"answer of the wrong type": {body: `["` + pin + `"]`, want: "the answer is not a"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got []received
			client := newServer(t, answer{http.StatusOK, tt.body}, &got)
			var out struct {
				Key string `json:"key"`
				Pin int32  `json:"pin"`
			}

			err := client.Do(t.Context(), http.MethodGet, client.FactsURL("things"), nil, &out)

			want := "decoding the answer to GET /v2/facts/proj/env/things: " + tt.want
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("Do() error = %v, want one starting with %q", err, want)
			}
			for _, credential := range append([]string{pin}, mockpermit.Credentials...) {
				if strings.Contains(err.Error(), credential) {
					t.Errorf("Do() error = %q, want it without %q", err, credential)
				}
			}
			if common.IsNotFoundErr(err) {
				t.Errorf("Do() error = %v counts as not found", err)
			}
		})
	}
}

// TestDoFailsBeforeAnAnswer checks that Do fails, with an error that says which
// step failed and does not count as not found, when the body cannot be encoded,
// the request cannot be made or sent, or its answer cannot be read.
func TestDoFailsBeforeAnAnswer(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	truncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "{")
	}))
	defer truncated.Close()
	tests := []struct {
		name   string
		client *Client
		body   any
		want   string
	}{
		{"body not encodable", testClient(http.DefaultClient, "http://api.example.com"),
			make(chan int), "encoding the body of the POST request: "},
		{"bad URL", testClient(http.DefaultClient, "http://api.example.com\x7f"), nil,
			"creating the POST request: "},
		{"server unreachable", testClient(closed.Client(), closed.URL), nil,
			"sending the request: "},
		{"answer cut short", testClient(truncated.Client(), truncated.URL), nil,
			"reading the answer to POST /v2/facts/proj/env/things: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.client.Do(t.Context(), http.MethodPost, tt.client.FactsURL("things"),
				tt.body, nil)
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) ||
				common.IsNotFoundErr(err) {
				t.Errorf("Do() error = %v, want one starting with %q, not counted as "+
					"not found", err, tt.want)
			}
		})
	}
}

// TestDoRefusesDotSegments checks that Do sends no request whose path has a "."
// or ".." segment, which a server or proxy could resolve to another path, such as
// the parent of the object, and that it still sends keys that only hold dots.
func TestDoRefusesDotSegments(t *testing.T) {
	tests := []struct {
		name, key string
		refused   bool
	}{
		{name: "parent", key: "..", refused: true},
		{name: "same path", key: ".", refused: true},
		{name: "three dots", key: "..."},
		{name: "dots in a key", key: "a..b"},
		{name: "escaped dots", key: "%2E%2E"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []received
			client := newServer(t, answer{http.StatusNoContent, ""}, &got)

			err := client.Do(t.Context(), http.MethodDelete,
				client.SchemaURL("groups", "g", "users", tt.key), nil, nil)

			if !tt.refused {
				if err != nil || len(got) != 1 {
					t.Errorf("Do() error = %v, requests = %d, want the request sent", err,
						len(got))
				}
				return
			}
			want := "creating the DELETE request to /v2/schema/proj/env/groups/g/users/" +
				tt.key + `: the provider cannot send the key or ID "` + tt.key + `"`
			if err == nil || !strings.HasPrefix(err.Error(), want) ||
				common.IsNotFoundErr(err) {
				t.Errorf("Do() error = %v, want one starting with %q", err, want)
			}
			if len(got) != 0 {
				t.Errorf("requests = %+v, want none", got)
			}
		})
	}
}

// TestDoStopsWhenCanceled cancels the context while the server holds the request,
// and checks that Do returns at once with an error that wraps context.Canceled.
func TestDoStopsWhenCanceled(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	client := testClient(server.Client(), server.URL)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-arrived
		cancel()
	}()

	err := client.Do(ctx, http.MethodGet, client.FactsURL("things"), nil, nil)

	if !errors.Is(err, context.Canceled) || common.IsNotFoundErr(err) {
		t.Errorf("Do() error = %v, want one that wraps context.Canceled", err)
	}
}

// TestURLs checks each URL builder: the area, the API key's project and
// environment where the area has them, and each segment escaped as one path
// segment.
func TestURLs(t *testing.T) {
	client := New(Config{URL: "https://api.example.com", ProjectID: "p/1",
		EnvironmentID: "e 1"})
	tests := []struct {
		name, got, want string
	}{
		{"schema", client.SchemaURL("groups", "dev/ops#1?x y", "roles"),
			"https://api.example.com/v2/schema/p%2F1/e%201/groups/dev%2Fops%231%3Fx%20y/roles"},
		{"schema with a parent segment", client.SchemaURL("groups", "g", "users", ".."),
			"https://api.example.com/v2/schema/p%2F1/e%201/groups/g/users/%2E%2E"},
		{"schema with a current segment", client.SchemaURL("groups", "g", "users", "."),
			"https://api.example.com/v2/schema/p%2F1/e%201/groups/g/users/%2E"},
		{"schema with dots in a segment", client.SchemaURL("users", "...", "a..b"),
			"https://api.example.com/v2/schema/p%2F1/e%201/users/.../a..b"},
		{"schema without segments", client.SchemaURL(),
			"https://api.example.com/v2/schema/p%2F1/e%201"},
		{"facts", client.FactsURL("proxy_configs", "a:b"),
			"https://api.example.com/v2/facts/p%2F1/e%201/proxy_configs/a:b"},
		{"environment facts", client.EnvironmentFactsURL("proj 2", "env/2", "email_configurations"),
			"https://api.example.com/v2/facts/proj%202/env%2F2/email_configurations"},
		{"elements", client.ElementsURL("config", "c1"),
			"https://api.example.com/v2/elements/p%2F1/e%201/config/c1"},
		{"projects", client.ProjectsURL("p/1", "envs"),
			"https://api.example.com/v2/projects/p%2F1/envs"},
		{"projects without segments", client.ProjectsURL(), "https://api.example.com/v2/projects"},
		{"API keys", client.APIKeysURL("p/1", "e 1"),
			"https://api.example.com/v2/api-key/p%2F1/e%201"},
		{"API keys without segments", client.APIKeysURL(), "https://api.example.com/v2/api-key"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s URL = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

// TestScopeIDs checks that the client returns the organization, project and
// environment IDs of its configuration, and "" for each it has none of.
func TestScopeIDs(t *testing.T) {
	client := New(Config{OrganizationID: "org", ProjectID: "proj", EnvironmentID: "env"})
	organization, project, environment := client.OrganizationID(), client.ProjectID(),
		client.EnvironmentID()
	if organization != "org" || project != "proj" || environment != "env" {
		t.Errorf("OrganizationID(), ProjectID(), EnvironmentID() = %q, %q, %q, want "+
			"\"org\", \"proj\", \"env\"", organization, project, environment)
	}
	client = New(Config{})
	organization, project, environment = client.OrganizationID(), client.ProjectID(),
		client.EnvironmentID()
	if organization != "" || project != "" || environment != "" {
		t.Errorf("OrganizationID(), ProjectID(), EnvironmentID() without a scope = %q, %q, "+
			"%q, want none", organization, project, environment)
	}
}
