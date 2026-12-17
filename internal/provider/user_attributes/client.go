package user_attributes

import (
	"context"
	"net/http"

	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

type userAttributesClient struct {
	client *permit.Client
	// api sends the create, read and update requests, whose answers the provider
	// decodes into AttributeRead itself, with its description and timestamps as the
	// resource reports them.
	api *apiclient.Client
}

// attributeCreate is the body that creates a resource attribute. The provider
// sends the key, the type and the description always, the description "" when the
// configuration has none.
type attributeCreate struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

// attributeUpdate is the body that updates a resource attribute: its type and its
// description, "" to clear the description.
type attributeUpdate struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// attributeURL returns the URL of the user attributes, or of the user attribute with
// the key or ID ident when one is given.
func (c *userAttributesClient) attributeURL(ident ...string) string {
	return c.api.SchemaURL(append([]string{"resources", UserKey, "attributes"}, ident...)...)
}

func (c *userAttributesClient) Create(ctx context.Context, plan userAttributeModel) (userAttributeModel, error) {
	body := attributeCreate{
		Key:         plan.Key.ValueString(),
		Type:        plan.Type.ValueString(),
		Description: plan.Description.ValueString(),
	}

	var created AttributeRead
	err := c.api.Do(ctx, http.MethodPost, c.attributeURL(), body, &created)
	if err != nil {
		return userAttributeModel{}, err
	}
	return tfModelFromAPI(created), nil
}

func (c *userAttributesClient) Read(ctx context.Context, key string) (userAttributeModel, error) {
	var read AttributeRead
	err := c.api.Do(ctx, http.MethodGet, c.attributeURL(key), nil, &read)
	if err != nil {
		return userAttributeModel{}, err
	}
	return tfModelFromAPI(read), nil
}

func (c *userAttributesClient) Delete(ctx context.Context, key string) error {
	return c.client.ResourceAttributes.Delete(ctx, UserKey, key)
}

func (c *userAttributesClient) Update(ctx context.Context, key string, plan userAttributeModel) (userAttributeModel, error) {
	body := attributeUpdate{
		Type:        plan.Type.ValueString(),
		Description: plan.Description.ValueString(),
	}

	var updated AttributeRead
	err := c.api.Do(ctx, http.MethodPatch, c.attributeURL(key), body, &updated)
	if err != nil {
		return userAttributeModel{}, err
	}
	return tfModelFromAPI(updated), nil
}
