package tenants

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type tenantClient struct {
	client *permit.Client
	// api sends the update request. Its hand-built body sends the name even when
	// it is empty, which the SDK's omitzero model would drop.
	api *apiclient.Client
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

// tenantUpdate is the body of a tenant update. The provider builds it instead of
// using the SDK's model so that the v2 SDK's omitzero semantics do not drop a name
// the configuration set to "": unlike the SDK's TenantUpdate.Name, this Name is
// always sent, as the create always sends it. The description and attributes keep
// the SDK's types and omitzero semantics, so they are sent exactly as before.
type tenantUpdate struct {
	Name        string                             `json:"name"`
	Description models.Optional[string]            `json:"description,omitzero"`
	Attributes  models.Optional[models.Attributes] `json:"attributes,omitzero"`
}

// Update sends the plan's name, description and attributes. The name is always
// sent, so a name of "" replaces the stored name instead of being kept. For a
// description the configuration leaves out, the plan has the state's description
// or an unknown one, which the request leaves out, so Permit keeps it; a
// description of "" is sent and clears it. The API replaces a tenant's attributes
// whole and keeps them when the request leaves them out, so attributes left out of
// the configuration are sent as {} to clear them.
func (c *tenantClient) Update(ctx context.Context, plan tenantModel) (tenantModel, error) {
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return tenantModel{}, fmt.Errorf("attributes: %w", err)
	}
	if attributes == nil {
		attributes = map[string]any{}
	}

	body := tenantUpdate{
		Name:        plan.Name.ValueString(),
		Description: optionalDescription(plan.Description),
		Attributes:  models.Some(models.Attributes(attributes)),
	}

	var updatedTenant models.TenantRead
	err = c.api.Do(ctx, http.MethodPatch, c.api.FactsURL("tenants", plan.Key.ValueString()),
		body, &updatedTenant)
	if err != nil {
		return tenantModel{}, err
	}

	return tfModelFromTenantRead(updatedTenant, plan)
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
