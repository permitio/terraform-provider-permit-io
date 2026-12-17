package relations

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

type relationModel struct {
	Id             types.String `tfsdk:"id"`
	Key            types.String `tfsdk:"key"`
	Name           types.String `tfsdk:"name"`
	Description    types.String `tfsdk:"description"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`

	SubjectResource   types.String `tfsdk:"subject_resource"`
	ObjectResource    types.String `tfsdk:"object_resource"`
	SubjectResourceId types.String `tfsdk:"subject_resource_id"`
	ObjectResourceId  types.String `tfsdk:"object_resource_id"`
}

var invalidModel = relationModel{}

func tfModelFromSDK(m models.RelationRead) relationModel {
	r := relationModel{}
	r.Id = types.StringValue(m.ID)
	r.Key = types.StringValue(m.Key)
	r.Name = types.StringValue(m.Name)
	// The v2 SDK reads a relation with no description as an empty string, where v1
	// read a nil pointer; keep the provider's null so an omitted description stays
	// null in state.
	r.Description = types.StringNull()
	if m.Description != "" {
		r.Description = types.StringValue(m.Description)
	}
	r.SubjectResourceId = types.StringValue(m.SubjectResourceID)
	r.SubjectResource = types.StringValue(m.SubjectResource)
	r.ObjectResourceId = types.StringValue(m.ObjectResourceID)
	r.ObjectResource = types.StringValue(m.ObjectResource)
	r.EnvironmentId = types.StringValue(m.EnvironmentID)
	r.ProjectId = types.StringValue(m.ProjectID)
	r.OrganizationId = types.StringValue(m.OrganizationID)
	r.CreatedAt = types.StringValue(m.CreatedAt.String())
	r.UpdatedAt = types.StringValue(m.UpdatedAt.String())

	return r
}
