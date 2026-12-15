package tenants

import (
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type tenantModel struct {
	Id             types.String         `tfsdk:"id"`
	OrganizationId types.String         `tfsdk:"organization_id"`
	ProjectId      types.String         `tfsdk:"project_id"`
	EnvironmentId  types.String         `tfsdk:"environment_id"`
	CreatedAt      types.String         `tfsdk:"created_at"`
	UpdatedAt      types.String         `tfsdk:"updated_at"`
	LastActionAt   types.String         `tfsdk:"last_action_at"`
	Key            types.String         `tfsdk:"key"`
	Name           types.String         `tfsdk:"name"`
	Description    types.String         `tfsdk:"description"`
	Attributes     jsontypes.Normalized `tfsdk:"attributes"`
}

// tfModelFromTenantRead returns the model of the tenant the API answered with.
// prior is the plan or the prior state. The model keeps prior's attributes when
// the API holds the same attributes (see common.OptionalJSONObjectValue), and
// prior's description as descriptionValue says.
func tfModelFromTenantRead(m models.TenantRead, prior tenantModel) (tenantModel, error) {
	r := tenantModel{}
	r.Id = types.StringValue(m.Id)
	r.Key = types.StringValue(m.Key)
	r.Name = types.StringValue(m.Name)
	r.Description = descriptionValue(m.Description, prior.Description)
	r.EnvironmentId = types.StringValue(m.EnvironmentId)
	r.ProjectId = types.StringValue(m.ProjectId)
	r.OrganizationId = types.StringValue(m.OrganizationId)
	r.CreatedAt = types.StringValue(m.CreatedAt.String())
	r.UpdatedAt = types.StringValue(m.UpdatedAt.String())
	r.LastActionAt = types.StringValue(m.LastActionAt.String())

	attributes, err := common.OptionalJSONObjectValue(m.Attributes, prior.Attributes)
	if err != nil {
		return tenantModel{}, fmt.Errorf("encoding the attributes: %w", err)
	}
	r.Attributes = attributes

	return r, nil
}

// descriptionValue returns the description of a tenant that the API answered
// with, where prior is the description of the plan or the prior state. A
// description is cleared by setting it to "", so when prior is "" and the API
// answers with no description, the value stays "" and matches the plan.
func descriptionValue(api *string, prior types.String) types.String {
	if api == nil && prior.Equal(types.StringValue("")) {
		return prior
	}
	return types.StringPointerValue(api)
}
