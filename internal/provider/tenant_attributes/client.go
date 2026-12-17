package tenant_attributes

import (
	"context"
	"net/http"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

type tenantAttributesClient struct {
	// api sends every request, whose answers the provider decodes into
	// AttributeRead itself, with its description and timestamps as the resource
	// reports them.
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

// attributeURL returns the URL of the tenant attributes, or of the tenant attribute
// with the key or ID ident when one is given.
func (c *tenantAttributesClient) attributeURL(ident ...string) string {
	return c.api.SchemaURL(append([]string{"resources", TenantKey, "attributes"}, ident...)...)
}

func (c *tenantAttributesClient) Create(ctx context.Context, plan tenantAttributeModel) (tenantAttributeModel, error) {
	body := attributeCreate{
		Key:         plan.Key.ValueString(),
		Type:        plan.Type.ValueString(),
		Description: plan.Description.ValueString(),
	}

	var created AttributeRead
	err := c.api.Do(ctx, http.MethodPost, c.attributeURL(), body, &created)
	if err != nil {
		return tenantAttributeModel{}, err
	}
	return tfModelFromAPI(created), nil
}

func (c *tenantAttributesClient) Read(ctx context.Context, key string) (tenantAttributeModel, error) {
	var read AttributeRead
	err := c.api.Do(ctx, http.MethodGet, c.attributeURL(key), nil, &read)
	if err != nil {
		return tenantAttributeModel{}, err
	}
	return tfModelFromAPI(read), nil
}

func (c *tenantAttributesClient) Delete(ctx context.Context, key string) error {
	return c.api.Do(ctx, http.MethodDelete, c.attributeURL(key), nil, nil)
}

func (c *tenantAttributesClient) Update(ctx context.Context, key string, plan tenantAttributeModel) (tenantAttributeModel, error) {
	body := attributeUpdate{
		Type:        plan.Type.ValueString(),
		Description: plan.Description.ValueString(),
	}

	var updated AttributeRead
	err := c.api.Do(ctx, http.MethodPatch, c.attributeURL(key), body, &updated)
	if err != nil {
		return tenantAttributeModel{}, err
	}
	return tfModelFromAPI(updated), nil
}
