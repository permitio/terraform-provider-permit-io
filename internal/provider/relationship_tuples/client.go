package relationship_tuples

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// tuplesPerPage is the page size find asks the tuple list for.
const tuplesPerPage = 100

// maxTuplePages bounds how many pages find lists, so that an API that keeps
// answering with other tuples cannot keep a refresh listing forever.
const maxTuplePages = 1000

// tupleClient sends the relationship tuple requests through apiclient. The API has
// no request that reads one tuple, so the client finds a tuple in the list of the
// tuples with its subject, relation and object.
type tupleClient struct {
	api *apiclient.Client
}

// create creates the tuple of plan and returns it as the API returned it. The API
// answers the create of a tuple that exists with that tuple, so the caller checks
// with find first.
func (c *tupleClient) create(ctx context.Context, plan tupleModel) (tupleModel, error) {
	keys := keysOf(plan)
	body := tupleCreate{Subject: keys.Subject, Relation: keys.Relation, Object: keys.Object}
	if !plan.Tenant.IsUnknown() {
		body.Tenant = plan.Tenant.ValueStringPointer()
	}
	var tuple TupleRead
	if err := c.api.Do(ctx, http.MethodPost, c.api.FactsURL("relationship_tuples"), body,
		&tuple); err != nil {
		return tupleModel{}, err
	}
	return tuple.toModel(), nil
}

// find returns the tuple with these keys, and whether there is one. It lists the
// tuples filtered by the subject, the relation and the object, which holds this
// tuple and no other, so one request finds it or shows it missing. It asks for the
// next page only while a page holds other tuples alone, which only an API that
// ignored the filters would send.
func (c *tupleClient) find(ctx context.Context, keys tupleKeys) (tupleModel, bool, error) {
	list := apiclient.List{
		URL: c.api.FactsURL("relationship_tuples"),
		Query: url.Values{
			"subject":  {keys.Subject},
			"relation": {keys.Relation},
			"object":   {keys.Object},
		},
		PerPage:  tuplesPerPage,
		MaxPages: maxTuplePages,
	}
	var tuple TupleRead
	found, err := apiclient.WalkPages(ctx, c.api, list, func(item TupleRead) bool {
		tuple = item
		return item.Subject == keys.Subject && item.Relation == keys.Relation &&
			item.Object == keys.Object
	})
	if err != nil {
		return tupleModel{}, false, fmt.Errorf("list the relationship tuples with subject %q, "+
			"relation %q and object %q: %w", keys.Subject, keys.Relation, keys.Object, err)
	}
	if !found {
		return tupleModel{}, false, nil
	}
	return tuple.toModel(), true, nil
}

// delete deletes the tuple with these keys.
func (c *tupleClient) delete(ctx context.Context, keys tupleKeys) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.FactsURL("relationship_tuples"), keys, nil)
}
