package relationship_tuples

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// reportsIsParentOfMemo is the tuple each test of the client sends or looks for.
var reportsIsParentOfMemo = tupleKeys{
	Subject: "folder:reports", Relation: "parent", Object: "document:memo",
}

// testClient returns a client that sends its requests to url, in the mock's
// project and environment.
func testClient(url string) tupleClient {
	return tupleClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}
}

// TestClientRequestsReachTheirRoutes checks that each request the client sends
// reaches the mock's route for it.
func TestClientRequestsReachTheirRoutes(t *testing.T) {
	model := tupleModel{
		Subject:  types.StringValue(reportsIsParentOfMemo.Subject),
		Relation: types.StringValue(reportsIsParentOfMemo.Relation),
		Object:   types.StringValue(reportsIsParentOfMemo.Object),
		Tenant:   types.StringNull(),
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.RelationshipTuples,
		map[string]func(ctx context.Context, url string){
			"relationship_tuples.create (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _ = c.create(ctx, model)
			},
			"relationship_tuples.find (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_, _, _ = c.find(ctx, reportsIsParentOfMemo)
			},
			"relationship_tuples.delete (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				_ = c.delete(ctx, reportsIsParentOfMemo)
			},
		})
}

// TestFind answers the tuple list with pages, as an API that ignored some or all
// of the filters would, and checks that find takes only the tuple with the same
// subject, relation and object, asks for the next page while it has not found it,
// and reports a failed page as an error that names the tuple.
func TestFind(t *testing.T) {
	const memoTuple = `{"id": "t1", "subject": "folder:reports", "relation": "parent",
		"object": "document:memo", "tenant": "acme"}`
	tests := []struct {
		name string
		// pages are the bodies of the pages, from page 1; past them the list is [].
		pages     []string
		status    int
		wantFound bool
		wantErr   string
		wantPages int
	}{
		{name: "found", pages: []string{"[" + memoTuple + "]"}, wantFound: true, wantPages: 1},
		{name: "none", pages: []string{"[]"}, wantPages: 1},
		{
			name: "other tuples only",
			pages: []string{`[
				{"id": "t2", "subject": "folder:other", "relation": "parent",
				 "object": "document:memo", "tenant": "acme"},
				{"id": "t3", "subject": "folder:reports", "relation": "owner",
				 "object": "document:memo", "tenant": "acme"},
				{"id": "t4", "subject": "folder:reports", "relation": "parent",
				 "object": "document:other", "tenant": "acme"}]`},
			wantPages: 2,
		},
		{
			name: "on a later page",
			pages: []string{
				`[{"id": "t2", "subject": "folder:other", "relation": "parent",
				   "object": "document:memo", "tenant": "acme"}]`,
				"[" + memoTuple + "]",
			},
			wantFound: true, wantPages: 2,
		},
		{
			name: "server error", status: http.StatusInternalServerError,
			wantErr: `list the relationship tuples with subject "folder:reports", relation ` +
				`"parent" and object "document:memo": page 1: API request failed with ` +
				`status 500`,
			wantPages: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pagesRead := 0
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					pagesRead++
					wantQuery := url.Values{
						"subject": {"folder:reports"}, "relation": {"parent"},
						"object": {"document:memo"}, "per_page": {"100"},
						"page": {r.URL.Query().Get("page")},
					}
					if r.URL.Path != "/v2/facts/"+mockpermit.ProjectID+"/"+
						mockpermit.EnvironmentID+"/relationship_tuples" ||
						r.URL.RawQuery != wantQuery.Encode() {
						t.Errorf("request %s %s, want the tuple list with the three filters",
							r.Method, r.URL)
					}
					if tt.status != 0 {
						w.WriteHeader(tt.status)
						_, _ = w.Write([]byte(`{"detail": "Internal Server Error"}`))
						return
					}
					body := "[]"
					if pagesRead <= len(tt.pages) {
						body = tt.pages[pagesRead-1]
					}
					_, _ = w.Write([]byte(body))
				}))
			t.Cleanup(server.Close)
			c := testClient(server.URL)

			got, found, err := c.find(t.Context(), reportsIsParentOfMemo)

			switch {
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("find() error = %v, want one containing %q", err, tt.wantErr)
			case tt.wantErr == "" && err != nil:
				t.Errorf("find() error = %v, want none", err)
			}
			if found != tt.wantFound {
				t.Errorf("find() found = %v, want %v", found, tt.wantFound)
			}
			if tt.wantFound && (got.Id.ValueString() != "t1" || got.Tenant.ValueString() != "acme" ||
				keysOf(got) != reportsIsParentOfMemo) {
				t.Errorf("find() = %+v, want the tuple t1 in acme", got)
			}
			if pagesRead != tt.wantPages {
				t.Errorf("find() read %d pages, want %d", pagesRead, tt.wantPages)
			}
		})
	}
}

// TestFindTakesA404AsNotFound checks that a 404 to the list stays an error that
// IsNotFoundErr recognises, which Read takes as a tuple that is gone.
func TestFindTakesA404AsNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error_code": "NOT_FOUND", "message": "relation not found"}`))
	}))
	t.Cleanup(server.Close)
	c := testClient(server.URL)

	_, _, err := c.find(t.Context(), reportsIsParentOfMemo)

	if !common.IsNotFoundErr(err) {
		t.Errorf("find() error = %v, want one IsNotFoundErr recognises", err)
	}
}
