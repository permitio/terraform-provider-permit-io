package user_attributes

import (
	"context"
	"net/http"

	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
)

type userAttributesClient struct {
	client *permit.Client
	// api sends the create, read and update requests, whose answers the provider
	// decodes into AttributeRead: the SDK cannot decode an attribute of type object
	// or object_array.
	api *apiclient.Client
}

// attributeURL returns the URL of the user attributes, or of the user attribute with
// the key or ID ident when one is given.
func (c *userAttributesClient) attributeURL(ident ...string) string {
	return c.api.SchemaURL(append([]string{"resources", UserKey, "attributes"}, ident...)...)
}

func (c *userAttributesClient) Create(ctx context.Context, plan userAttributeModel) (userAttributeModel, error) {
	attributeCreate := models.ResourceAttributeCreate{}
	attributeCreate.SetKey(plan.Key.ValueString())
	attributeCreate.SetType(models.AttributeType(plan.Type.ValueString()))
	attributeCreate.SetDescription(plan.Description.ValueString())

	var created AttributeRead
	err := c.api.Do(ctx, http.MethodPost, c.attributeURL(), attributeCreate, &created)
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
	return c.client.Api.ResourceAttributes.Delete(ctx, UserKey, key)
}

func (c *userAttributesClient) Update(ctx context.Context, key string, plan userAttributeModel) (userAttributeModel, error) {
	attributeUpdate := models.ResourceAttributeUpdate{}
	attributeUpdate.SetType(models.AttributeType(plan.Type.ValueString()))
	attributeUpdate.SetDescription(plan.Description.ValueString())

	var updated AttributeRead
	err := c.api.Do(ctx, http.MethodPatch, c.attributeURL(key), attributeUpdate, &updated)
	if err != nil {
		return userAttributeModel{}, err
	}
	return tfModelFromAPI(updated), nil
}
