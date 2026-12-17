package role_assignments

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

type RoleAssignmentModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	User           types.String `tfsdk:"user"`
	Role           types.String `tfsdk:"role"`
	Tenant         types.String `tfsdk:"tenant"`
	CreatedAt      types.String `tfsdk:"created_at"`
}

func tfModelFromRoleAssignmentRead(assignment models.RoleAssignmentRead) RoleAssignmentModel {
	return RoleAssignmentModel{
		Id:             types.StringValue(assignment.ID),
		OrganizationId: types.StringValue(assignment.OrganizationID),
		ProjectId:      types.StringValue(assignment.ProjectID),
		EnvironmentId:  types.StringValue(assignment.EnvironmentID),
		User:           types.StringValue(assignment.User),
		Role:           types.StringValue(assignment.Role),
		Tenant:         types.StringValue(assignment.Tenant),
		CreatedAt:      types.StringValue(assignment.CreatedAt.String()),
	}
}
