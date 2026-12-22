package resource_action_groups

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// actionGroupClient sends the action group requests through apiclient: the SDK
// leaves an empty description out of a create, and reads a null description and an
// empty one alike.
type actionGroupClient struct {
	api *apiclient.Client
}

// groupURL returns the URL of the action groups of the resource with key
// resourceKey, followed by segments.
func (c *actionGroupClient) groupURL(resourceKey string, segments ...string) string {
	return c.api.SchemaURL(append([]string{"resources", resourceKey, "action_groups"},
		segments...)...)
}

// create creates the planned action group and returns it as the API returned it.
func (c *actionGroupClient) create(ctx context.Context, plan actionGroupModel) (
	actionGroupModel, error,
) {
	actions, attributes, err := requestFields(ctx, plan)
	if err != nil {
		return actionGroupModel{}, err
	}
	body := actionGroupCreate{
		Key:         plan.Key.ValueString(),
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueStringPointer(),
		Actions:     actions,
		Attributes:  attributes,
	}
	var group ActionGroupRead
	err = c.api.Do(ctx, http.MethodPost, c.groupURL(plan.Resource.ValueString()), body, &group)
	if err != nil {
		return actionGroupModel{}, err
	}
	return group.toModel(ctx, plan.Resource.ValueString(), plan.Attributes)
}

// read returns the action group with key key of the resource with key
// resourceKey. priorAttributes is the attributes of the prior state; see toModel.
func (c *actionGroupClient) read(ctx context.Context, resourceKey, key string,
	priorAttributes jsontypes.Normalized,
) (actionGroupModel, error) {
	var group ActionGroupRead
	err := c.api.Do(ctx, http.MethodGet, c.groupURL(resourceKey, key), nil, &group)
	if err != nil {
		return actionGroupModel{}, err
	}
	return group.toModel(ctx, resourceKey, priorAttributes)
}

// update sends the planned name, description, actions and attributes, and returns
// the action group as the API returned it.
func (c *actionGroupClient) update(ctx context.Context, plan actionGroupModel) (
	actionGroupModel, error,
) {
	actions, attributes, err := requestFields(ctx, plan)
	if err != nil {
		return actionGroupModel{}, err
	}
	body := actionGroupUpdate{
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueStringPointer(),
		Actions:     actions,
		Attributes:  attributes,
	}
	var group ActionGroupRead
	url := c.groupURL(plan.Resource.ValueString(), plan.Key.ValueString())
	if err := c.api.Do(ctx, http.MethodPatch, url, body, &group); err != nil {
		return actionGroupModel{}, err
	}
	return group.toModel(ctx, plan.Resource.ValueString(), plan.Attributes)
}

// delete deletes the action group with key key of the resource with key
// resourceKey.
func (c *actionGroupClient) delete(ctx context.Context, resourceKey, key string) error {
	return c.api.Do(ctx, http.MethodDelete, c.groupURL(resourceKey, key), nil, nil)
}
