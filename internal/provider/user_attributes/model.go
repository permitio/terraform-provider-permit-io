package user_attributes

import (
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

const UserKey = "__user"

type userAttributeModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`

	ResourceId  types.String `tfsdk:"resource_id"`
	ResourceKey types.String `tfsdk:"resource_key"` // Will always be "__user"

	CreatedAt types.String `tfsdk:"created_at"`
	UpdatedAt types.String `tfsdk:"updated_at"`

	Type        types.String `tfsdk:"type"`
	Key         types.String `tfsdk:"key"`
	Description types.String `tfsdk:"description"`
}

// AttributeRead is a user attribute as the API returns it. The provider reads it
// itself, not with the SDK's model, because the SDK's AttributeType enum lacks
// object and object_array and fails on an attribute of either type. It is exported
// for apicoverage, which decodes the spec's answers into it.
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

func tfModelFromAPI(m AttributeRead) userAttributeModel {
	return userAttributeModel{
		Id:             types.StringValue(m.ID),
		OrganizationId: types.StringValue(m.OrganizationID),
		ProjectId:      types.StringValue(m.ProjectID),
		EnvironmentId:  types.StringValue(m.EnvironmentID),

		ResourceId:  types.StringValue(m.ResourceID),
		ResourceKey: types.StringValue(m.ResourceKey), // Always "__user" for user attributes

		CreatedAt: types.StringValue(m.CreatedAt.String()),
		UpdatedAt: types.StringValue(m.UpdatedAt.String()),

		Type:        types.StringValue(m.Type),
		Key:         types.StringValue(m.Key),
		Description: types.StringPointerValue(m.Description),
	}
}
