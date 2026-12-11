package user_attributes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/openapi"
	"github.com/permitio/permit-golang/pkg/permit"
)

// unreadableTypes are the attribute types Permit has that the SDK cannot decode, so
// the provider cannot read an attribute of one of them: known issue K1 in the
// provider's version 1 upgrade guide.
var unreadableTypes = []string{"object", "object_array"}

type userAttributesClient struct {
	client *permit.Client
}

func (c *userAttributesClient) Create(ctx context.Context, plan userAttributeModel) (userAttributeModel, error) {

	attributeType, err := models.NewAttributeTypeFromValue(plan.Type.ValueString())

	if err != nil {
		return userAttributeModel{}, err
	}

	attributeCreate := models.ResourceAttributeCreate{}
	attributeCreate.SetKey(plan.Key.ValueString())
	attributeCreate.SetType(*attributeType)
	attributeCreate.SetDescription(plan.Description.ValueString())

	createdAttribute, err := c.client.Api.ResourceAttributes.Create(ctx, UserKey, attributeCreate)

	if err != nil {
		return userAttributeModel{}, err
	}

	return tfModelFromSDK(*createdAttribute), nil
}

func (c *userAttributesClient) Read(ctx context.Context, key string) (userAttributeModel, error) {
	readAttribute, err := c.client.Api.ResourceAttributes.Get(ctx, UserKey, key)

	if err != nil {
		return userAttributeModel{}, explainUnreadableType(err)
	}

	return tfModelFromSDK(*readAttribute), nil
}

// explainUnreadableType returns err, the error of reading an attribute, or, when
// the SDK failed to decode an attribute whose type is in unreadableTypes, an error
// that names the known issue and what to do. It decides from the type in the
// answer's body, not from the SDK's message.
func explainUnreadableType(err error) error {
	var openAPIErr *openapi.GenericOpenAPIError
	if !errors.As(err, &openAPIErr) {
		return err
	}
	var attribute struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(openAPIErr.Body(), &attribute) != nil ||
		!slices.Contains(unreadableTypes, attribute.Type) {
		return err
	}
	return fmt.Errorf("its type in Permit is %q, which this version of the provider "+
		"cannot read yet (known issue K1 in the provider's version 1 upgrade guide). "+
		"Manage this attribute outside Terraform: remove it from the configuration, and "+
		"from the state with terraform state rm if the state holds it", attribute.Type)
}

func (c *userAttributesClient) Delete(ctx context.Context, key string) error {
	return c.client.Api.ResourceAttributes.Delete(ctx, UserKey, key)
}

func (c *userAttributesClient) Update(ctx context.Context, key string, plan userAttributeModel) (userAttributeModel, error) {
	attributeType, err := models.NewAttributeTypeFromValue(plan.Type.ValueString())

	if err != nil {
		return userAttributeModel{}, err
	}

	attributeUpdate := models.ResourceAttributeUpdate{}
	attributeUpdate.SetType(*attributeType)
	attributeUpdate.SetDescription(plan.Description.ValueString())

	updatedAttribute, err := c.client.Api.ResourceAttributes.Update(ctx, UserKey, key, attributeUpdate)

	if err != nil {
		return userAttributeModel{}, err
	}

	return tfModelFromSDK(*updatedAttribute), nil
}
