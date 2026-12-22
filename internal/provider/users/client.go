package users

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// userClient reads a user through the SDK for the permitio_user data source.
type userClient struct {
	client *permit.Client
}

func (c *userClient) Read(ctx context.Context, key string) (userModel, error) {
	userRead, err := c.client.Users.Get(ctx, key)
	if err != nil {
		return userModel{}, err
	}
	return tfModelFromUserRead(*userRead)
}

// userResourceClient sends the requests of the permitio_user resource through
// apiclient: the SDK leaves an empty email or name out of a create, and reads a null
// one and an empty one alike.
type userResourceClient struct {
	api *apiclient.Client
}

// create creates the planned user and returns it as the API returned it.
func (c *userResourceClient) create(ctx context.Context, plan userResourceModel) (
	userResourceModel, error,
) {
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return userResourceModel{}, fmt.Errorf("attributes: %w", err)
	}
	body := userCreate{
		Key:        plan.Key.ValueString(),
		Email:      plan.Email.ValueStringPointer(),
		FirstName:  plan.FirstName.ValueStringPointer(),
		LastName:   plan.LastName.ValueStringPointer(),
		Attributes: attributes,
	}
	var user userRead
	if err := c.api.Do(ctx, http.MethodPost, c.api.FactsURL("users"), body, &user); err != nil {
		return userResourceModel{}, err
	}
	return user.toModel(plan.Attributes)
}

// read returns the user with key key. priorAttributes is the attributes of the
// prior state; see toModel.
func (c *userResourceClient) read(ctx context.Context, key string,
	priorAttributes jsontypes.Normalized,
) (userResourceModel, error) {
	var user userRead
	err := c.api.Do(ctx, http.MethodGet, c.api.FactsURL("users", key), nil, &user)
	if err != nil {
		return userResourceModel{}, err
	}
	return user.toModel(priorAttributes)
}

// update sends the planned email, names and attributes, and returns the user as the
// API returned it.
func (c *userResourceClient) update(ctx context.Context, plan userResourceModel) (
	userResourceModel, error,
) {
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return userResourceModel{}, fmt.Errorf("attributes: %w", err)
	}
	if attributes == nil {
		attributes = map[string]any{}
	}
	body := userUpdate{
		Email:      plan.Email.ValueStringPointer(),
		FirstName:  plan.FirstName.ValueStringPointer(),
		LastName:   plan.LastName.ValueStringPointer(),
		Attributes: attributes,
	}
	var user userRead
	url := c.api.FactsURL("users", plan.Key.ValueString())
	if err := c.api.Do(ctx, http.MethodPatch, url, body, &user); err != nil {
		return userResourceModel{}, err
	}
	return user.toModel(plan.Attributes)
}

// delete deletes the user with key key.
func (c *userResourceClient) delete(ctx context.Context, key string) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.FactsURL("users", key), nil, nil)
}
