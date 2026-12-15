package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
)

// List is a list of the API that WalkPages reads a page at a time.
type List struct {
	// URL is the list's URL, without a query.
	URL string
	// Query holds the list's filters. WalkPages adds page and per_page to a copy.
	Query url.Values
	// PerPage is how many items WalkPages asks for in each page.
	PerPage int
	// MaxPages bounds how many pages WalkPages reads, so that an API that keeps
	// answering with full pages cannot keep it listing forever.
	MaxPages int
}

// WalkPages reads list page by page, from page 1, and calls visit with each item
// until visit returns true, and then returns true. It returns false once a page is
// empty, or once it has seen as many items as the total_count of a page that has
// one. A page can hold fewer items than it was asked for and still not be the
// last, since total_count can count items that the API leaves out of the pages, so
// a short page does not end the walk. A page is either an object with the items in
// "data" and an optional "total_count", or a bare array of items. WalkPages fails
// when a request fails, wrapping the error with the page's number, and when it
// reaches list.MaxPages without reaching the last page.
func WalkPages[T any](
	ctx context.Context, client *Client, list List, visit func(item T) bool,
) (bool, error) {
	query := url.Values{}
	maps.Copy(query, list.Query)
	query.Set("per_page", strconv.Itoa(list.PerPage))
	seen := 0
	for number := 1; number <= list.MaxPages; number++ {
		query.Set("page", strconv.Itoa(number))
		var current Page[T]
		err := client.Do(ctx, http.MethodGet, list.URL+"?"+query.Encode(), nil, &current)
		if err != nil {
			return false, fmt.Errorf("page %d: %w", number, err)
		}
		for _, item := range current.Data {
			if visit(item) {
				return true, nil
			}
		}
		seen += len(current.Data)
		if len(current.Data) == 0 || current.TotalCount != nil && seen >= *current.TotalCount {
			return false, nil
		}
	}
	return false, fmt.Errorf("stopped after %d pages of up to %d items without reaching the "+
		"last page", list.MaxPages, list.PerPage)
}

// Page is one page of a list. It is exported for apicoverage, which decodes the
// spec's answers to the lists the provider reads into it.
type Page[T any] struct {
	Data []T
	// TotalCount is nil when the page does not have one.
	TotalCount *int
}

// UnmarshalJSON decodes a page that is a bare array of items, or an object with the
// items in "data" and an optional "total_count". An object without "data" is not a
// page: read as an empty one, it would end a walk and make an object that exists
// look deleted. encoding/json passes data without the whitespace around it.
func (p *Page[T]) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(data, []byte("[")) {
		p.TotalCount = nil
		return json.Unmarshal(data, &p.Data)
	}
	var fields struct {
		Data       *[]T `json:"data"`
		TotalCount *int `json:"total_count"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields.Data == nil {
		return errors.New("the page has no data list")
	}
	p.Data, p.TotalCount = *fields.Data, fields.TotalCount
	return nil
}
