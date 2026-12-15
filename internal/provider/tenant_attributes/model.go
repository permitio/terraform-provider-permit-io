package tenant_attributes

import (
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

const TenantKey = "__tenant"

type tenantAttributeModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`

	ResourceId  types.String `tfsdk:"resource_id"`
	ResourceKey types.String `tfsdk:"resource_key"` // Will always be "__tenant"

	CreatedAt types.String `tfsdk:"created_at"`
	UpdatedAt types.String `tfsdk:"updated_at"`

	Type        types.String `tfsdk:"type"`
	Key         types.String `tfsdk:"key"`
	Description types.String `tfsdk:"description"`
}

// AttributeRead is a tenant attribute as the API returns it. The provider reads it
// itself, not with the SDK's model, because the SDK's AttributeType enum lacks
// object and object_array and fails on an attribute of either type.
type AttributeRead struct {
	Type           string    `json:"type"`
	Description    *string   `json:"description"`
	Key            string    `json:"key"`
	ID             string    `json:"id"`
	ResourceID     string    `json:"resource_id"`
	ResourceKey    string    `json:"resource_key"`
	OrganizationID string    `json:"organization_id"`
	ProjectID      string    `json:"project_id"`
	EnvironmentID  string    `json:"environment_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func tfModelFromAPI(m AttributeRead) tenantAttributeModel {
	return tenantAttributeModel{
		Id:             types.StringValue(m.ID),
		OrganizationId: types.StringValue(m.OrganizationID),
		ProjectId:      types.StringValue(m.ProjectID),
		EnvironmentId:  types.StringValue(m.EnvironmentID),

		ResourceId:  types.StringValue(m.ResourceID),
		ResourceKey: types.StringValue(m.ResourceKey), // Always "__tenant" for tenant attributes

		CreatedAt: types.StringValue(m.CreatedAt.String()),
		UpdatedAt: types.StringValue(m.UpdatedAt.String()),

		Type:        types.StringValue(m.Type),
		Key:         types.StringValue(m.Key),
		Description: types.StringPointerValue(m.Description),
	}
}
