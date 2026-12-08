package resource_instance_role_assignments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/config"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

const (
	listPath = "/v2/facts/proj/env/role_assignments"
	handbook = "document:handbook"
)

// handbookReader is alice's assignment of the reader role on the handbook in acme,
// which each test reads.
var handbookReader = ResourceInstanceRoleAssignmentModel{
	User:             types.StringValue("alice"),
	Role:             types.StringValue("reader"),
	Tenant:           types.StringValue("acme"),
	Resource:         types.StringValue("document"),
	ResourceInstance: types.StringValue("handbook"),
}

// assignment returns alice's assignment of the reader role in acme on instance, as
// the role assignment list returns it.
func assignment(instance string) map[string]string {
	return map[string]string{
		"id": "assignment-" + instance, "user": "alice", "role": "reader",
		"tenant": "acme", "resource_instance": instance,
		"user_id": "u", "role_id": "r", "tenant_id": "t", "organization_id": "org",
		"project_id": "proj", "environment_id": "env", "created_at": "2026-01-01T00:00:00Z",
	}
}

// otherInstances returns n instances other than the handbook.
func otherInstances(n int) []string {
	instances := make([]string, n)
	for i := range instances {
		instances[i] = fmt.Sprintf("document:other-%d", i)
	}
	return instances
}

// testAPI returns a connection to url through httpClient, with the API key "key",
// in the project proj and the environment env.
func testAPI(httpClient *http.Client, url string) *config.API {
	return &config.API{
		HTTPClient: httpClient, URL: url, Key: "key", ProjectID: "proj", EnvironmentID: "env",
	}
}

// wantListQuery is the query of a list of alice's assignments of the reader role in
// acme on the handbook, without the page number.
var wantListQuery = url.Values{
	"user": {"alice"}, "role": {"reader"}, "tenant": {"acme"},
	"resource_instance": {handbook}, "per_page": {"100"},
}

// listedPage returns the page number of a request for a page of wantListQuery, or
// an error that describes how the request differs from one.
func listedPage(r *http.Request) (int, error) {
	query := r.URL.Query()
	page, err := strconv.Atoi(query.Get("page"))
	query.Del("page")
	sameFilters := maps.EqualFunc(query, wantListQuery, slices.Equal[[]string])
	if r.Method != http.MethodGet || r.URL.Path != listPath || err != nil ||
		len(r.URL.Query()["page"]) != 1 || !sameFilters ||
		r.Header.Get("Authorization") != "Bearer key" {
		return 0, fmt.Errorf("unexpected request %s %s, want a page of %s?%s with the API key",
			r.Method, r.URL, listPath, wantListQuery.Encode())
	}
	return page, nil
}

// TestHTTPRoutesMatchTheClient sends the list request Read builds itself to a mock
// that serves only the route for it, and checks that the route receives it.
func TestHTTPRoutesMatchTheClient(t *testing.T) {
	mockpermit.CheckHTTPRoutes(t, mockpermit.RoleAssignments,
		map[string]func(ctx context.Context, url string){
			"resource_instance_role_assignments.listAssignmentsPage (HTTP)": func(
				ctx context.Context, url string,
			) {
				client := resourceInstanceRoleAssignmentClient{api: &config.API{
					HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
					ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
				}}
				_, _ = client.Read(ctx, handbookReader)
			},
		})
}

func TestRead(t *testing.T) {
	tests := []struct {
		name string
		// instances are alice's assignments of the reader role in acme, in list order.
		instances []string
		// ignoreFilter makes the stub list every one of instances, as an API that
		// ignored the resource instance filter would.
		ignoreFilter bool
		// shortFirst leaves the first five assignments out of page 1, which makes the
		// page short without being the last.
		shortFirst bool
		// errOn is the number of the request that fails with errStatus.
		errOn     int
		errStatus int
		// body replaces the list on every page.
		body      string
		wantErr   string // "" means found
		notFound  bool
		wantPages []int
	}{
		// The handbook comes after 250 other assignments, past two full pages, but the
		// list of the handbook holds it alone.
		{
			name:      "found among many",
			instances: append(otherInstances(250), handbook),
			wantPages: []int{1},
		},
		{
			name:      "missing among many",
			instances: otherInstances(250),
			wantErr:   "not found",
			notFound:  true,
			wantPages: []int{1},
		},
		{
			name:      "no assignments",
			wantErr:   "not found",
			notFound:  true,
			wantPages: []int{1},
		},
		// An API that ignored the filter would list every assignment, and Read still
		// finds the one on the handbook, or none, by reading every page.
		{
			name:         "filter ignored, later page",
			instances:    append(otherInstances(250), handbook),
			ignoreFilter: true,
			wantPages:    []int{1, 2, 3},
		},
		{
			name:         "filter ignored, short page before the last",
			instances:    append(otherInstances(100), handbook),
			ignoreFilter: true,
			shortFirst:   true,
			wantPages:    []int{1, 2},
		},
		{
			name:         "filter ignored, missing",
			instances:    otherInstances(250),
			ignoreFilter: true,
			wantErr:      "not found",
			notFound:     true,
			wantPages:    []int{1, 2, 3, 4},
		},
		// A failed page fails the refresh and never reads as a deletion, except a 404.
		{
			name:      "server error",
			instances: []string{handbook},
			errOn:     1,
			errStatus: http.StatusInternalServerError,
			wantErr: "list role assignments (page 1): API request failed with status 500: " +
				`{"detail": "Internal Server Error"}`,
			wantPages: []int{1},
		},
		{
			name:         "server error on a later page",
			instances:    append(otherInstances(250), handbook),
			ignoreFilter: true,
			errOn:        2,
			errStatus:    http.StatusInternalServerError,
			wantErr:      "list role assignments (page 2): ",
			wantPages:    []int{1, 2},
		},
		{
			name:      "not found",
			instances: []string{handbook},
			errOn:     1,
			errStatus: http.StatusNotFound,
			wantErr:   "list role assignments (page 1): API request failed with status 404",
			notFound:  true,
			wantPages: []int{1},
		},
		{
			name:      "not a list",
			body:      `{"detail": "not a list"}`,
			wantErr:   "list role assignments (page 1): failed to parse response: ",
			wantPages: []int{1},
		},
		{
			name:      "assignment without its required fields",
			body:      `[{"resource_instance": "document:handbook"}]`,
			wantErr:   "list role assignments (page 1): failed to parse response: ",
			wantPages: []int{1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var pages []int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page, err := listedPage(r)
				if err != nil {
					t.Error(err)
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				pages = append(pages, page)
				// A walk that never stops fails here instead of hanging until the test timeout.
				if len(pages) > 20 {
					t.Errorf("too many requests: %v", pages)
					http.Error(w, "too many requests", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if len(pages) == tt.errOn {
					w.WriteHeader(tt.errStatus)
					_, _ = fmt.Fprintf(w, `{"detail": %q}`, http.StatusText(tt.errStatus))
					return
				}
				if tt.body != "" {
					_, _ = io.WriteString(w, tt.body)
					return
				}

				instances := tt.instances
				if !tt.ignoreFilter {
					instances = slices.DeleteFunc(slices.Clone(instances),
						func(instance string) bool { return instance != handbook })
				}
				start := min((page-1)*assignmentsPerPage, len(instances))
				end := min(page*assignmentsPerPage, len(instances))
				if tt.shortFirst && page == 1 {
					start = min(5, end)
				}
				listed := []map[string]string{}
				for _, instance := range instances[start:end] {
					listed = append(listed, assignment(instance))
				}
				if err := json.NewEncoder(w).Encode(listed); err != nil {
					t.Errorf("writing the response: %v", err)
				}
			}))
			defer server.Close()
			client := resourceInstanceRoleAssignmentClient{
				api: testAPI(server.Client(), server.URL),
			}

			got, err := client.Read(t.Context(), handbookReader)

			want := handbookReader
			want.Id = types.StringValue("assignment-" + handbook)
			want.OrganizationId = types.StringValue("org")
			want.ProjectId = types.StringValue("proj")
			want.EnvironmentId = types.StringValue("env")
			want.CreatedAt = types.StringValue("2026-01-01 00:00:00 +0000 UTC")
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("Read() error = %v, want nil", err)
			case tt.wantErr == "" && got != want:
				t.Errorf("Read() = %+v, want %+v", got, want)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("Read() error = %v, want one containing %q", err, tt.wantErr)
			}
			// resource.go removes the assignment from state when common.IsNotFoundErr
			// reports the error as not found, and fails the refresh on any other error.
			if err != nil && common.IsNotFoundErr(err) != tt.notFound {
				t.Errorf("Read() error = %v: IsNotFoundErr = %v, want %v",
					err, !tt.notFound, tt.notFound)
			}
			if !slices.Equal(pages, tt.wantPages) {
				t.Errorf("Read() requested pages %v, want %v", pages, tt.wantPages)
			}
		})
	}
}

// TestReadStopsAtThePageLimit runs Read against an API that answers every page with
// a full page of assignments on other documents, and checks that Read gives up after
// maxAssignmentPages pages with an error that says so, instead of listing forever or
// reporting the assignment as gone.
func TestReadStopsAtThePageLimit(t *testing.T) {
	var mu sync.Mutex
	var pages []int
	fullPage := make([]map[string]string, assignmentsPerPage)
	for i, instance := range otherInstances(assignmentsPerPage) {
		fullPage[i] = assignment(instance)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, err := listedPage(r)
		mu.Lock()
		pages = append(pages, page)
		tooMany := len(pages) > maxAssignmentPages
		mu.Unlock()
		if err != nil || tooMany {
			t.Errorf("unexpected request %s, after %d pages: %v", r.URL, maxAssignmentPages, err)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(fullPage); err != nil {
			t.Errorf("writing the response: %v", err)
		}
	}))
	defer server.Close()
	client := resourceInstanceRoleAssignmentClient{api: testAPI(server.Client(), server.URL)}

	_, err := client.Read(t.Context(), handbookReader)

	want := `stopped after 1000 pages of up to 100 assignments of role "reader" to user ` +
		`"alice" in tenant "acme" on "document:handbook" without reaching the last page`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Read() error = %v, want one containing %q", err, want)
	}
	if common.IsNotFoundErr(err) {
		t.Errorf("Read() error = %v counts as not found, which would drop the assignment", err)
	}
	if len(pages) != maxAssignmentPages || pages[0] != 1 ||
		pages[len(pages)-1] != maxAssignmentPages {
		t.Errorf("Read() listed %d pages, want pages 1 to %d", len(pages), maxAssignmentPages)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestReadNeedsTheProviderConfiguration checks that a client the provider has not
// configured, or configured with an API key that is not scoped to one environment,
// fails Read without sending a request, with an error that does not count as not
// found.
func TestReadNeedsTheProviderConfiguration(t *testing.T) {
	blocked := &http.Client{Transport: roundTripFunc(
		func(r *http.Request) (*http.Response, error) {
			t.Errorf("sent %s %s", r.Method, r.URL)
			return nil, errors.New("requests are blocked in this test")
		})}
	tests := []struct {
		name string
		api  *config.API
		want error
	}{
		{name: "not configured", want: errNotConfigured},
		{
			name: "no HTTP client",
			api: &config.API{
				URL: "https://api.example.com", Key: "key", ProjectID: "proj", EnvironmentID: "env",
			},
			want: errNotConfigured,
		},
		{
			name: "no project",
			api: &config.API{
				HTTPClient: blocked, URL: "https://api.example.com", Key: "key",
				EnvironmentID: "env",
			},
			want: errNoEnvironment,
		},
		{
			name: "no environment",
			api: &config.API{
				HTTPClient: blocked, URL: "https://api.example.com", Key: "key", ProjectID: "proj",
			},
			want: errNoEnvironment,
		},
	}
	for _, tt := range tests {
		client := resourceInstanceRoleAssignmentClient{api: tt.api}
		_, err := client.Read(t.Context(), handbookReader)
		if !errors.Is(err, tt.want) || common.IsNotFoundErr(err) {
			t.Errorf("%s: Read() error = %v, want %v, not counted as not found", tt.name, err,
				tt.want)
		}
	}
}

// TestReadFailsWhenTheRequestFails checks that Read fails, with an error that says
// which step failed and does not count as not found, when the request cannot be
// made, cannot be sent, or its answer cannot be read.
func TestReadFailsWhenTheRequestFails(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	truncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "[")
	}))
	defer truncated.Close()
	tests := []struct {
		name string
		api  *config.API
		want string
	}{
		{"bad URL", testAPI(http.DefaultClient, "http://api.example.com\x7f"),
			"list role assignments (page 1): failed to create request: "},
		{"server unreachable", testAPI(closed.Client(), closed.URL),
			"list role assignments (page 1): failed to execute request: "},
		{"answer cut short", testAPI(truncated.Client(), truncated.URL),
			"list role assignments (page 1): failed to read response body: "},
	}
	for _, tt := range tests {
		client := resourceInstanceRoleAssignmentClient{api: tt.api}
		_, err := client.Read(t.Context(), handbookReader)
		if err == nil || !strings.HasPrefix(err.Error(), tt.want) || common.IsNotFoundErr(err) {
			t.Errorf("%s: Read() error = %v, want one starting with %q, not counted as "+
				"not found", tt.name, err, tt.want)
		}
	}
}

// TestReadErrorsRedactCredentials answers the list with an error that echoes the API
// key and other credentials, and checks that neither Read's error nor the
// diagnostic the resource makes of it shows them.
func TestReadErrorsRedactCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, mockpermit.CredentialsBody)
	}))
	defer server.Close()
	api := testAPI(server.Client(), server.URL)
	api.Key = mockpermit.APIKey
	client := resourceInstanceRoleAssignmentClient{api: api}

	_, err := client.Read(t.Context(), handbookReader)

	if err == nil {
		t.Fatal("Read() error = nil, want the API's 400")
	}
	detail := common.APIErrorDetail("read", "resource instance role assignment",
		"alice:reader:document:handbook:acme", err)
	for _, shown := range []string{err.Error(), detail} {
		for _, credential := range append([]string{mockpermit.APIKey},
			mockpermit.Credentials...) {
			if strings.Contains(shown, credential) {
				t.Errorf("%q shows %q", shown, credential)
			}
		}
	}
	want := "400 Bad Request: " + mockpermit.RedactedCredentialsBody
	if !strings.HasSuffix(detail, want) {
		t.Errorf("APIErrorDetail =\n%q, want it to end with\n%q", detail, want)
	}
}
