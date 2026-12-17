package tenants

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type tenantClient struct {
	client *permit.Client
}

func (c *tenantClient) Create(ctx context.Context, plan tenantModel) (tenantModel, error) {
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return tenantModel{}, fmt.Errorf("attributes: %w", err)
	}

	tenantCreate := models.TenantCreate{
		Key:         plan.Key.ValueString(),
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueString(),
		Attributes:  attributes,
	}

	createdTenant, err := c.client.Tenants.Create(ctx, tenantCreate)

	if err != nil {
		return tenantModel{}, err
	}

	return tfModelFromTenantRead(*createdTenant, plan)
}

// Read returns the tenant with the key of prior, the prior state; see
// tfModelFromTenantRead.
func (c *tenantClient) Read(ctx context.Context, prior tenantModel) (tenantModel, error) {
	tenantRead, err := c.client.Tenants.Get(ctx, prior.Key.ValueString())

	if err != nil {
		return tenantModel{}, err
	}

	return tfModelFromTenantRead(*tenantRead, prior)
}

// Update sends the plan's name, description and attributes. For a description
// the configuration leaves out, the plan has the state's description or an
// unknown one, which the request leaves out, so Permit keeps it; a description of
// "" is sent and clears it. The API replaces a tenant's attributes whole and keeps
// them when the request leaves them out, so attributes left out of the
// configuration are sent as {} to clear them.
func (c *tenantClient) Update(ctx context.Context, plan tenantModel) (tenantModel, error) {
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return tenantModel{}, fmt.Errorf("attributes: %w", err)
	}
	if attributes == nil {
		attributes = map[string]any{}
	}

	tenantUpdate := models.TenantUpdate{
		Name:        plan.Name.ValueString(),
		Description: optionalDescription(plan.Description),
		Attributes:  models.Some(models.Attributes(attributes)),
	}

	updatedTenant, err := c.client.Tenants.Update(ctx, plan.Key.ValueString(), tenantUpdate)

	if err != nil {
		return tenantModel{}, err
	}

	return tfModelFromTenantRead(*updatedTenant, plan)
}

func (c *tenantClient) Delete(ctx context.Context, key string) error {
	return c.client.Tenants.Delete(ctx, key)
}

// optionalDescription returns the description an update sends: the planned value
// when it is known, which clears the description when it is "", as the provider
// clears it; unset when the plan leaves it null or unknown, so the API keeps the
// stored description. v1 sent a *string, nil to leave the field out.
func optionalDescription(s types.String) models.Optional[string] {
	if s.IsNull() || s.IsUnknown() {
		return models.Optional[string]{}
	}
	return models.Some(s.ValueString())
}
