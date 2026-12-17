package relations

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type relationClient struct {
	client *permit.Client
	// api reads a relation and sends the create request. The read keeps a description
	// of "" apart from none, and the create body carries an explicit empty
	// description, which the SDK's models cannot do.
	api *apiclient.Client
}

// relationCreate is the body of a relation create. The provider builds it instead
// of using the SDK's model so that the v2 SDK's omitzero semantics do not drop an
// explicit empty description: a description the configuration leaves out is sent as
// a nil pointer, which the request omits, and one set to the empty string is sent
// as "".
type relationCreate struct {
	Key             string  `json:"key"`
	Name            string  `json:"name"`
	Description     *string `json:"description,omitempty"`
	SubjectResource string  `json:"subject_resource"`
}

func (c *relationClient) Create(ctx context.Context, plan relationModel) (relationModel, error) {
	body := relationCreate{
		Key:             plan.Key.ValueString(),
		Name:            plan.Name.ValueString(),
		Description:     common.KnownStringPointer(plan.Description),
		SubjectResource: plan.SubjectResource.ValueString(),
	}
	var created relationRead
	err := c.api.Do(ctx, http.MethodPost,
		c.api.SchemaURL("resources", plan.ObjectResource.ValueString(), "relations"),
		body, &created)
	if err != nil {
		return invalidModel, err
	}
	return tfModelFromSDK(created, plan.Description), nil
}

func (c *relationClient) Read(
	ctx context.Context, objectResourceKey, key string, prior types.String,
) (relationModel, error) {
	var read relationRead
	err := c.api.Do(ctx, http.MethodGet,
		c.api.SchemaURL("resources", objectResourceKey, "relations", key), nil, &read)
	if err != nil {
		return invalidModel, err
	}

	return tfModelFromSDK(read, prior), nil
}

func (c *relationClient) Delete(ctx context.Context, objectResourceKey, key string) error {
	return c.client.ResourceRelations.Delete(ctx, objectResourceKey, key)
}
