package tenant_attributes

import (
	"context"
	"net/http"

	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

type tenantAttributesClient struct {
	// api sends every request, whose answers the provider decodes into
	// AttributeRead: the SDK cannot decode an attribute of type object or
	// object_array.
	api *apiclient.Client
}

// attributeURL returns the URL of the tenant attributes, or of the tenant attribute
// with the key or ID ident when one is given.
func (c *tenantAttributesClient) attributeURL(ident ...string) string {
	return c.api.SchemaURL(append([]string{"resources", TenantKey, "attributes"}, ident...)...)
}

func (c *tenantAttributesClient) Create(ctx context.Context, plan tenantAttributeModel) (tenantAttributeModel, error) {
	attributeCreate := models.ResourceAttributeCreate{}
	attributeCreate.SetKey(plan.Key.ValueString())
	attributeCreate.SetType(models.AttributeType(plan.Type.ValueString()))
	attributeCreate.SetDescription(plan.Description.ValueString())

	var created AttributeRead
	err := c.api.Do(ctx, http.MethodPost, c.attributeURL(), attributeCreate, &created)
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
	attributeUpdate := models.ResourceAttributeUpdate{}
	attributeUpdate.SetType(models.AttributeType(plan.Type.ValueString()))
	attributeUpdate.SetDescription(plan.Description.ValueString())

	var updated AttributeRead
	err := c.api.Do(ctx, http.MethodPatch, c.attributeURL(key), attributeUpdate, &updated)
	if err != nil {
		return tenantAttributeModel{}, err
	}
	return tfModelFromAPI(updated), nil
}
