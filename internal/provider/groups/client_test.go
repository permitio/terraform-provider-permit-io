package groups

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	client := func(url string) groupClient {
		return groupClient{api: apiclient.New(apiclient.Config{
			HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
			ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
		})}
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.Groups,
		map[string]func(ctx context.Context, url string){
			"groups.create (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.create(ctx, groupCreate{Key: "engineering", Tenant: "acme",
					ResourceType: "group"})
			},
			"groups.read (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.read(ctx, "team", "engineering")
			},
			"groups.delete (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.delete(ctx, "team", "engineering")
			},
			"groups.tenantKey (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.tenantKey(ctx, "acme")
			},
		})
	mockpermit.CheckHTTPRoutes(t, mockpermit.GroupMembers,
		map[string]func(ctx context.Context, url string){
			"groups.addMember (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.addMember(ctx, "engineering", "alice", "acme")
			},
			"groups.removeMember (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.removeMember(ctx, "engineering", "alice", "acme")
			},
			"groups.hasMember (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.hasMember(ctx, "engineering", "alice")
			},
		})
	mockpermit.CheckHTTPRoutes(t, mockpermit.GroupNesting,
		map[string]func(ctx context.Context, url string){
			"groups.addChild (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.addChild(ctx, "engineering", "platform")
			},
			"groups.removeChild (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_ = c.removeChild(ctx, "engineering", "platform")
			},
			"groups.findChild (HTTP)": func(ctx context.Context, url string) {
				c := client(url)
				_, _ = c.findChild(ctx, "engineering", "platform")
			},
		})
}

// TestReadResourceTypeDefaultsToGroup checks that an answer without a resource
// type, or with an empty one, is a group of the API's default type.
func TestReadResourceTypeDefaultsToGroup(t *testing.T) {
	empty, team := "", "team"
	tests := []struct {
		name string
		read groupRead
		want string
	}{
		{"missing", groupRead{}, "group"},
		{"empty", groupRead{ResourceType: &empty}, "group"},
		{"set", groupRead{ResourceType: &team}, "team"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.read.resourceType(); got != tt.want {
				t.Errorf("resourceType() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTenantKeyNeedsAKey checks that a tenant read answered without a key fails,
// rather than giving the group an empty tenant.
func TestTenantKeyNeedsAKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id": "`+mockpermit.ObjectID(1)+`"}`)
	}))
	t.Cleanup(server.Close)
	client := groupClient{api: apiclient.New(apiclient.Config{
		HTTPClient: server.Client(), URL: server.URL, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}

	key, err := client.tenantKey(t.Context(), mockpermit.ObjectID(1))

	if err == nil || err.Error() != "the API answered without the tenant's key" {
		t.Errorf("tenantKey() = %q, %v, want the error for a missing key", key, err)
	}
}

// scriptedClient returns a client of a server that answers the nth request with
// the nth of answers, a status and a body, and the paths and queries of the
// requests it received. A request past the last answer fails the test.
func scriptedClient(t *testing.T, answers ...scriptedAnswer) (groupClient, *[]string) {
	t.Helper()
	var received []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = append(received, r.URL.Path+"?"+r.URL.RawQuery)
		if len(received) > len(answers) {
			t.Errorf("request %d, %s %s: want at most %d requests", len(received), r.Method,
				r.URL, len(answers))
			w.WriteHeader(http.StatusTeapot)
			return
		}
		answer := answers[len(received)-1]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = io.WriteString(w, answer.body)
	}))
	t.Cleanup(server.Close)
	return groupClient{api: apiclient.New(apiclient.Config{
		HTTPClient: server.Client(), URL: server.URL, Key: mockpermit.APIKey,
		ProjectID: "proj", EnvironmentID: "env",
	})}, &received
}

// scriptedAnswer is an answer of the server of scriptedClient.
type scriptedAnswer struct {
	status int
	body   string
}

// page returns a 200 answer with a page of items, which total_count counts.
func page(items ...string) scriptedAnswer {
	return scriptedAnswer{http.StatusOK, fmt.Sprintf(`{"data": [%s], "total_count": %d}`,
		strings.Join(items, ", "), len(items))}
}

// TestFindMember checks that findMember finds a user by key or ID, walks the users
// once more after a miss, and fails on an error of either walk.
func TestFindMember(t *testing.T) {
	const firstPage = "/v2/schema/proj/env/groups/engineering/users?page=1&per_page=100"
	alice := `{"id": "` + mockpermit.ObjectID(3) + `", "key": "alice"}`
	failed := scriptedAnswer{http.StatusInternalServerError, `{}`}
	tests := []struct {
		name      string
		user      string
		answers   []scriptedAnswer
		want      bool
		wantErr   string
		wantPages int
	}{
		{name: "by key", user: "alice", answers: []scriptedAnswer{page(alice)}, want: true,
			wantPages: 1},
		{name: "by ID", user: mockpermit.ObjectID(3), answers: []scriptedAnswer{page(alice)},
			want: true, wantPages: 1},
		{name: "on the second walk", user: "alice",
			answers: []scriptedAnswer{page(), page(alice)}, want: true, wantPages: 2},
		{name: "missing", user: "bob", answers: []scriptedAnswer{page(alice), page(alice)},
			wantPages: 2},
		{name: "the first walk fails", user: "alice", answers: []scriptedAnswer{failed},
			wantErr: `list users of group "engineering": page 1: `, wantPages: 1},
		{name: "the second walk fails", user: "alice",
			answers: []scriptedAnswer{page(), failed},
			wantErr: `list users of group "engineering": page 1: `, wantPages: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, received := scriptedClient(t, tt.answers...)

			found, err := client.findMember(t.Context(), "engineering", tt.user)

			checkFound(t, found, err, tt.want, tt.wantErr)
			checkPages(t, *received, firstPage, tt.wantPages)
		})
	}
}

// TestHasMember checks that hasMember finds a user by key, and walks the users
// once before it reports a miss or an error.
func TestHasMember(t *testing.T) {
	const firstPage = "/v2/schema/proj/env/groups/engineering/users?page=1&per_page=100"
	alice := `{"id": "` + mockpermit.ObjectID(3) + `", "key": "alice"}`
	tests := []struct {
		name    string
		user    string
		answer  scriptedAnswer
		want    bool
		wantErr string
	}{
		{name: "found", user: "alice", answer: page(alice), want: true},
		{name: "missing", user: "bob", answer: page(alice)},
		{name: "the walk fails", user: "alice",
			answer:  scriptedAnswer{http.StatusInternalServerError, `{}`},
			wantErr: `list users of group "engineering": page 1: `},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, received := scriptedClient(t, tt.answer)

			found, err := client.hasMember(t.Context(), "engineering", tt.user)

			checkFound(t, found, err, tt.want, tt.wantErr)
			checkPages(t, *received, firstPage, 1)
		})
	}
}

// TestFindChild checks that findChild finds a child of the resource type group by
// key or ID, and not a child of another type with the key; that it walks the
// children once more after a miss; and that it fails on an error.
func TestFindChild(t *testing.T) {
	const firstPage = "/v2/schema/proj/env/groups/engineering/children?page=1&per_page=100"
	child := func(resourceType string) string {
		return `{"id": "` + mockpermit.ObjectID(7) + `", "group_instance_key": "platform",
			"group_tenant": "acme", "group_resource_type_key": ` + resourceType + `}`
	}
	tests := []struct {
		name      string
		child     string
		answers   []scriptedAnswer
		want      bool
		wantErr   string
		wantPages int
	}{
		{name: "by key", child: "platform", answers: []scriptedAnswer{page(child(`"group"`))},
			want: true, wantPages: 1},
		{name: "by key, with no type", child: "platform",
			answers: []scriptedAnswer{page(child("null"))}, want: true, wantPages: 1},
		{name: "by ID", child: mockpermit.ObjectID(7),
			answers: []scriptedAnswer{page(child(`"group"`))}, want: true, wantPages: 1},
		{name: "of another type", child: "platform",
			answers:   []scriptedAnswer{page(child(`"team"`)), page(child(`"team"`))},
			wantPages: 2},
		{name: "on the second walk", child: "platform",
			answers: []scriptedAnswer{page(), page(child(`"group"`))}, want: true,
			wantPages: 2},
		{name: "the walk fails", child: "platform",
			answers: []scriptedAnswer{{http.StatusInternalServerError, `{}`}},
			wantErr: `list children of group "engineering": page 1: `, wantPages: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, received := scriptedClient(t, tt.answers...)

			found, err := client.findChild(t.Context(), "engineering", tt.child)

			checkFound(t, found, err, tt.want, tt.wantErr)
			checkPages(t, *received, firstPage, tt.wantPages)
		})
	}
}

// TestFindOnALaterPage checks that findMember and findChild read the next page
// while total_count says that the list holds more, and find the user or child on
// the second page.
func TestFindOnALaterPage(t *testing.T) {
	const base = "/v2/schema/proj/env/groups/engineering/"
	group := func(key string) string {
		return `{"group_instance_key": "` + key + `", "group_resource_type_key": "group"}`
	}
	ofTwo := func(item string) scriptedAnswer {
		return scriptedAnswer{http.StatusOK, `{"data": [` + item + `], "total_count": 2}`}
	}
	tests := []struct {
		name    string
		list    string
		answers []scriptedAnswer
		find    func(groupClient) (bool, error)
	}{
		{name: "member", list: "users",
			answers: []scriptedAnswer{ofTwo(`{"key": "bob"}`), ofTwo(`{"key": "alice"}`)},
			find: func(c groupClient) (bool, error) {
				return c.findMember(t.Context(), "engineering", "alice")
			}},
		{name: "child", list: "children",
			answers: []scriptedAnswer{ofTwo(group("infra")), ofTwo(group("platform"))},
			find: func(c groupClient) (bool, error) {
				return c.findChild(t.Context(), "engineering", "platform")
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, received := scriptedClient(t, tt.answers...)

			found, err := tt.find(client)

			checkFound(t, found, err, true, "")
			want := []string{
				base + tt.list + "?page=1&per_page=100", base + tt.list + "?page=2&per_page=100",
			}
			if !slices.Equal(*received, want) {
				t.Errorf("requests = %q, want %q", *received, want)
			}
		})
	}
}

// checkFound fails the test unless found and err are want and an error that
// starts with wantErr, or no error when wantErr is empty.
func checkFound(t *testing.T, found bool, err error, want bool, wantErr string) {
	t.Helper()
	if wantErr == "" && err != nil || wantErr != "" &&
		(err == nil || !strings.HasPrefix(err.Error(), wantErr)) {
		t.Fatalf("err = %v, want an error starting with %q", err, wantErr)
	}
	if found != want {
		t.Errorf("found = %v, want %v", found, want)
	}
}

// checkPages fails the test unless received holds want requests, each for
// firstPage: each walk reads one page, whose total_count ends it.
func checkPages(t *testing.T, received []string, firstPage string, want int) {
	t.Helper()
	if len(received) != want {
		t.Errorf("requests = %q, want %d", received, want)
	}
	for _, got := range received {
		if got != firstPage {
			t.Errorf("request = %q, want %q", got, firstPage)
		}
	}
}
