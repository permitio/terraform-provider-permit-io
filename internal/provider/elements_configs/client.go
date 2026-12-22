package elements_configs

import (
	"context"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

// elementsConfigClient sends the Elements config requests through apiclient: the
// SDK leaves email_notifications out of a create when it is false, and cannot send the
// null that clears a webhook's bearer_token.
type elementsConfigClient struct {
	api *apiclient.Client
}

// configURL returns the URL of the Elements config with key key.
func (c *elementsConfigClient) configURL(key string) string {
	return c.api.ElementsURL("config", key)
}

// create creates the planned Elements config. Its answer can leave out the roles
// that the request gave levels, so read the config after it.
func (c *elementsConfigClient) create(ctx context.Context, plan elementsConfigModel) error {
	fields, err := requestFields(ctx, plan, types.MapNull(levelSetType))
	if err != nil {
		return err
	}
	body := configCreate{Key: plan.Key.ValueString(), configFields: fields}
	return c.api.Do(ctx, http.MethodPost, c.api.ElementsURL("config"), body, nil)
}

// read returns the Elements config with key key. prior is the plan or the prior
// state; see toModel.
func (c *elementsConfigClient) read(ctx context.Context, key string,
	prior elementsConfigModel,
) (elementsConfigModel, error) {
	var config ConfigRead
	if err := c.api.Do(ctx, http.MethodGet, c.configURL(key), nil, &config); err != nil {
		return elementsConfigModel{}, err
	}
	return config.toModel(ctx, prior)
}

// update sends every planned field of the Elements config, and each role of the
// state that the plan takes off its level at UNCONFIGURED; see requestFields. Its
// answer can leave out the roles that the request moved, so read the config after
// it.
func (c *elementsConfigClient) update(ctx context.Context, plan, state elementsConfigModel,
) error {
	fields, err := requestFields(ctx, plan, state.RolesToLevels)
	if err != nil {
		return err
	}
	return c.api.Do(ctx, http.MethodPatch, c.configURL(plan.Key.ValueString()), fields, nil)
}

// delete deletes the Elements config with key key, which the API does on another
// path than the other requests.
func (c *elementsConfigClient) delete(ctx context.Context, key string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.ElementsURL(key), nil, nil)
}
