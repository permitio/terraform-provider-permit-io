package apiclient

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// pagesServer starts a server that answers the nth request with pages[n-1], or
// with an empty page after the last, and records each request's query. It returns
// a client of it and the recorded queries.
func pagesServer(t *testing.T, pages ...answer) (*Client, *[]url.Values) {
	t.Helper()
	var queries []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v2/facts/proj/env/things" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		queries = append(queries, r.URL.Query())
		reply := answer{http.StatusOK, `{"data": []}`}
		if len(queries) <= len(pages) {
			reply = pages[len(queries)-1]
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = fmt.Fprint(w, reply.body)
	}))
	t.Cleanup(server.Close)
	return testClient(server.Client(), server.URL), &queries
}

// itemsPage returns a page object with the items named in keys and, unless total
// is negative, a total_count.
func itemsPage(total int, keys ...string) answer {
	items := make([]string, len(keys))
	for i, key := range keys {
		items[i] = fmt.Sprintf(`{"key": %q}`, key)
	}
	page := `{"data": [` + strings.Join(items, ", ") + `]`
	if total >= 0 {
		page += `, "total_count": ` + strconv.Itoa(total)
	}
	return answer{http.StatusOK, page + "}"}
}

type item struct {
	Key string `json:"key"`
}

// TestWalkPages walks lists that end in each way WalkPages knows, looking for one
// item, and checks whether it found the item, its error, and the pages it read.
func TestWalkPages(t *testing.T) {
	tests := []struct {
		name      string
		pages     []answer
		find      string
		want      bool
		wantErr   string
		wantPages []int
	}{
		{name: "found on the first page", pages: []answer{itemsPage(4, "a", "b"),
			itemsPage(4, "c", "d")}, find: "b", want: true, wantPages: []int{1}},
		{name: "found on a later page", pages: []answer{itemsPage(4, "a", "b"),
			itemsPage(4, "c", "d")}, find: "d", want: true, wantPages: []int{1, 2}},
		{name: "missing, total_count reached", pages: []answer{itemsPage(4, "a", "b"),
			itemsPage(4, "c", "d")}, find: "e", wantPages: []int{1, 2}},
		{name: "missing, total_count reached on a short page",
			pages: []answer{itemsPage(1, "a")}, find: "e", wantPages: []int{1}},
		{name: "short page with more counted", pages: []answer{itemsPage(3, "a"),
			itemsPage(3, "b", "c")}, find: "c", want: true, wantPages: []int{1, 2}},
		{name: "missing, empty page without total_count",
			pages: []answer{itemsPage(-1, "a", "b")}, find: "e", wantPages: []int{1, 2}},
		{name: "empty first page", pages: []answer{itemsPage(0)}, find: "a",
			wantPages: []int{1}},
		{name: "bare arrays", pages: []answer{{http.StatusOK, `[{"key": "a"}]`},
			{http.StatusOK, ` [{"key": "b"}]`}}, find: "b", want: true, wantPages: []int{1, 2}},
		{name: "bare array, missing", pages: []answer{{http.StatusOK, `[{"key": "a"}]`},
			{http.StatusOK, `[]`}}, find: "b", wantPages: []int{1, 2}},
		{name: "failed later page", pages: []answer{itemsPage(-1, "a"),
			{http.StatusInternalServerError, `{"message": "down"}`}}, find: "b",
			wantErr: "page 2: API request failed with status 500", wantPages: []int{1, 2}},
		{name: "page without data", pages: []answer{{http.StatusOK, `{"total_count": 3}`}},
			find: "a", wantErr: "page 1: decoding the answer to GET " +
				"/v2/facts/proj/env/things: the page has no data list", wantPages: []int{1}},
		{name: "page with null data", pages: []answer{{http.StatusOK, `{"data": null}`}},
			find: "a", wantErr: "the page has no data list", wantPages: []int{1}},
		{name: "page not JSON", pages: []answer{{http.StatusOK, `[{"key": `}}, find: "a",
			wantErr: "page 1: decoding the answer", wantPages: []int{1}},
		{name: "page of the wrong type", pages: []answer{{http.StatusOK, `"a"`}}, find: "a",
			wantErr: "page 1: decoding the answer", wantPages: []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, queries := pagesServer(t, tt.pages...)
			list := List{URL: client.FactsURL("things"), PerPage: 2, MaxPages: 10}

			found, err := WalkPages(t.Context(), client, list, func(it item) bool {
				return it.Key == tt.find
			})

			if found != tt.want {
				t.Errorf("WalkPages() = %v, want %v", found, tt.want)
			}
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("WalkPages() error = %v, want none", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("WalkPages() error = %v, want one containing %q", err, tt.wantErr)
			}
			var pages []int
			for _, query := range *queries {
				page, _ := strconv.Atoi(query.Get("page"))
				pages = append(pages, page)
			}
			if !slices.Equal(pages, tt.wantPages) {
				t.Errorf("WalkPages() read pages %v, want %v", pages, tt.wantPages)
			}
		})
	}
}

// TestWalkPagesQuery checks that each page request carries the list's filters,
// page and per_page, and that the list's own query is left unchanged.
func TestWalkPagesQuery(t *testing.T) {
	client, queries := pagesServer(t, itemsPage(-1, "a"))
	filters := url.Values{"user": {"alice"}, "resource_instance": {"doc:handbook"}}
	list := List{URL: client.FactsURL("things"), Query: filters, PerPage: 50, MaxPages: 10}

	if _, err := WalkPages(t.Context(), client, list, func(item) bool { return false }); err != nil {
		t.Fatalf("WalkPages() error = %v", err)
	}

	for i, query := range *queries {
		want := url.Values{"user": {"alice"}, "resource_instance": {"doc:handbook"},
			"page": {strconv.Itoa(i + 1)}, "per_page": {"50"}}
		if query.Encode() != want.Encode() {
			t.Errorf("request %d query = %q, want %q", i+1, query.Encode(), want.Encode())
		}
	}
	if len(*queries) != 2 {
		t.Errorf("WalkPages() sent %d requests, want 2", len(*queries))
	}
	if len(filters) != 2 {
		t.Errorf("WalkPages() changed the list's query to %v", filters)
	}
}

// TestWalkPagesStopsAtMaxPages answers every page with full pages of other items
// and no total_count, and checks that WalkPages gives up after MaxPages pages with
// an error that says so and does not count as not found.
func TestWalkPagesStopsAtMaxPages(t *testing.T) {
	full := make([]answer, 10)
	for i := range full {
		full[i] = itemsPage(-1, "other", "other")
	}
	client, queries := pagesServer(t, full...)
	list := List{URL: client.FactsURL("things"), PerPage: 2, MaxPages: 3}

	found, err := WalkPages(t.Context(), client, list, func(it item) bool {
		return it.Key == "a"
	})

	want := "stopped after 3 pages of up to 2 items without reaching the last page"
	if found || err == nil || err.Error() != want {
		t.Errorf("WalkPages() = %v, %v, want false, %q", found, err, want)
	}
	if common.IsNotFoundErr(err) {
		t.Errorf("WalkPages() error = %v counts as not found", err)
	}
	if len(*queries) != 3 {
		t.Errorf("WalkPages() sent %d requests, want 3", len(*queries))
	}
}

// TestWalkPagesNotFound checks that a 404 on a page keeps counting as not found
// after WalkPages adds the page number.
func TestWalkPagesNotFound(t *testing.T) {
	client, _ := pagesServer(t, answer{http.StatusNotFound, `{"message": "no such list"}`})
	list := List{URL: client.FactsURL("things"), PerPage: 2, MaxPages: 3}

	_, err := WalkPages(t.Context(), client, list, func(item) bool { return false })

	if !errors.Is(err, common.ErrNotFound) || !strings.HasPrefix(err.Error(), "page 1: ") {
		t.Errorf("WalkPages() error = %v, want page 1's 404", err)
	}
}
